/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package controller

import (
	"context"
	"fmt"
	"time"

	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	bitbucketv1alpha1 "github.com/ada/adak8s-bb-operator/api/v1alpha1"
	"github.com/ada/adak8s-bb-operator/internal/bitbucket"
)

// BitbucketDefaultReviewerReconciler reconciles a BitbucketDefaultReviewer object
type BitbucketDefaultReviewerReconciler struct {
	client.Client
	Scheme          *runtime.Scheme
	BitbucketClient *bitbucket.Client
}

// +kubebuilder:rbac:groups=bitbucket.ada.com,resources=bitbucketdefaultreviewers,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=bitbucket.ada.com,resources=bitbucketdefaultreviewers/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=bitbucket.ada.com,resources=bitbucketdefaultreviewers/finalizers,verbs=update

// Reconcile handles the reconciliation loop for BitbucketDefaultReviewer resources.
func (r *BitbucketDefaultReviewerReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	log := logf.FromContext(ctx)

	// Fetch the BitbucketDefaultReviewer instance
	defaultReviewer := &bitbucketv1alpha1.BitbucketDefaultReviewer{}
	if err := r.Get(ctx, req.NamespacedName, defaultReviewer); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}

	log.Info("Reconciling BitbucketDefaultReviewer",
		"name", defaultReviewer.Name,
		"projectKey", defaultReviewer.Spec.ProjectKey,
		"repositorySlug", defaultReviewer.Spec.RepositorySlug,
	)

	// Handle deletion
	if !defaultReviewer.DeletionTimestamp.IsZero() {
		return r.reconcileDelete(ctx, defaultReviewer)
	}

	// Add finalizer if it doesn't exist
	if !controllerutil.ContainsFinalizer(defaultReviewer, bitbucketv1alpha1.FinalizerName) {
		controllerutil.AddFinalizer(defaultReviewer, bitbucketv1alpha1.FinalizerName)
		if err := r.Update(ctx, defaultReviewer); err != nil {
			return ctrl.Result{}, err
		}
		return ctrl.Result{Requeue: true}, nil
	}

	// Reconcile the default reviewer rule
	return r.reconcileNormal(ctx, defaultReviewer)
}

func (r *BitbucketDefaultReviewerReconciler) reconcileNormal(ctx context.Context, dr *bitbucketv1alpha1.BitbucketDefaultReviewer) (ctrl.Result, error) {
	log := logf.FromContext(ctx)

	// Resolve reviewer group references
	reviewerGroupIDs, err := r.resolveReviewerGroups(ctx, dr)
	if err != nil {
		log.Error(err, "Failed to resolve reviewer groups")
		r.setCondition(dr, bitbucketv1alpha1.ConditionTypeReviewerGroupResolved, metav1.ConditionFalse,
			bitbucketv1alpha1.ReasonReviewerGroupNotFound, err.Error())
		if statusErr := r.Status().Update(ctx, dr); statusErr != nil {
			log.Error(statusErr, "Failed to update status")
		}
		return ctrl.Result{RequeueAfter: 15 * time.Second}, nil
	}

	r.setCondition(dr, bitbucketv1alpha1.ConditionTypeReviewerGroupResolved, metav1.ConditionTrue,
		bitbucketv1alpha1.ReasonResolved, "All reviewer groups resolved")
	dr.Status.ResolvedReviewerGroupIDs = reviewerGroupIDs

	// Validate individual reviewers against Bitbucket project permissions;
	// skip unauthorized users so valid reviewers and groups can still be synced.
	validated, err := validateUsersProjectPermission(ctx, r.BitbucketClient, dr.Spec.ProjectKey, dr.Spec.RepositorySlug, dr.Spec.Reviewers)
	if err != nil {
		log.Error(err, "Failed to validate individual reviewer project permissions")
		r.setCondition(dr, bitbucketv1alpha1.ConditionTypeSynced, metav1.ConditionFalse,
			bitbucketv1alpha1.ReasonSyncFailed, fmt.Sprintf("Failed to validate reviewer permissions: %v", err))
		if statusErr := r.Status().Update(ctx, dr); statusErr != nil {
			log.Error(statusErr, "Failed to update status")
		}
		return ctrl.Result{RequeueAfter: 30 * time.Second}, nil
	}

	dr.Status.SyncedReviewers = validated.ValidUsernames
	dr.Status.SkippedReviewers = validated.SkippedUsers
	meta.SetStatusCondition(&dr.Status.Conditions, usersValidatedCondition(dr.Generation, validated.SkippedUsers))
	if len(validated.SkippedUsers) > 0 {
		log.Info("Skipped individual reviewers without Bitbucket project permission", "skippedCount", len(validated.SkippedUsers))
	}

	nextRequeue := requeueAfter
	if len(validated.SkippedUsers) > 0 {
		nextRequeue = skippedUsersRequeueAfter
	}

	reviewerRefs := make([]bitbucket.ReviewerRef, 0, len(validated.ValidUsers))
	for _, user := range validated.ValidUsers {
		reviewerRefs = append(reviewerRefs, bitbucket.ReviewerRef{ID: user.ID, Name: user.Name})
	}

	// Build reviewer group refs
	reviewerGroupRefs := make([]bitbucket.ReviewerGroupRef, 0, len(reviewerGroupIDs))
	for _, groupID := range reviewerGroupIDs {
		reviewerGroupRefs = append(reviewerGroupRefs, bitbucket.ReviewerGroupRef{ID: groupID})
	}

	// Build the desired condition
	desiredCondition := &bitbucket.DefaultReviewerCondition{
		SourceMatcher: bitbucket.RefMatcher{
			ID:   dr.Spec.SourceMatcher.ID,
			Type: bitbucket.RefMatcherType{ID: string(dr.Spec.SourceMatcher.Type)},
		},
		TargetMatcher: bitbucket.RefMatcher{
			ID:   dr.Spec.TargetMatcher.ID,
			Type: bitbucket.RefMatcherType{ID: string(dr.Spec.TargetMatcher.Type)},
		},
		Reviewers:         reviewerRefs,
		ReviewerGroups:    reviewerGroupRefs,
		RequiredApprovals: dr.Spec.RequiredApprovals,
	}

	// Check if condition already exists
	if dr.Status.ConditionID != nil {
		// Try to update existing condition
		_, err := r.BitbucketClient.UpdateDefaultReviewerCondition(ctx,
			dr.Spec.ProjectKey, dr.Spec.RepositorySlug, *dr.Status.ConditionID, desiredCondition)
		if err != nil {
			log.Error(err, "Failed to update default reviewer condition, will try to recreate")
			// Condition might have been deleted, try to recreate
			dr.Status.ConditionID = nil
		} else {
			log.Info("Successfully updated default reviewer condition", "conditionID", *dr.Status.ConditionID)
			now := metav1.Now()
			dr.Status.LastSyncedTime = &now
			dr.Status.ObservedGeneration = dr.Generation
			r.setCondition(dr, bitbucketv1alpha1.ConditionTypeSynced, metav1.ConditionTrue,
				bitbucketv1alpha1.ReasonSyncSuccess, "Default reviewer condition synced successfully")
			r.setCondition(dr, bitbucketv1alpha1.ConditionTypeReady, metav1.ConditionTrue,
				bitbucketv1alpha1.ReasonSyncSuccess, "Default reviewer condition is ready")
			if err := r.Status().Update(ctx, dr); err != nil {
				log.Error(err, "Failed to update status")
				return ctrl.Result{}, err
			}
			return ctrl.Result{RequeueAfter: nextRequeue}, nil
		}
	}

	// Create new condition
	created, err := r.BitbucketClient.CreateDefaultReviewerCondition(ctx,
		dr.Spec.ProjectKey, dr.Spec.RepositorySlug, desiredCondition)
	if err != nil {
		log.Error(err, "Failed to create default reviewer condition in Bitbucket")
		r.setCondition(dr, bitbucketv1alpha1.ConditionTypeSynced, metav1.ConditionFalse,
			bitbucketv1alpha1.ReasonSyncFailed, fmt.Sprintf("Failed to create default reviewer condition: %v", err))
		if statusErr := r.Status().Update(ctx, dr); statusErr != nil {
			log.Error(statusErr, "Failed to update status")
		}
		return ctrl.Result{RequeueAfter: 30 * time.Second}, nil
	}

	log.Info("Successfully created default reviewer condition", "conditionID", created.ID)
	dr.Status.ConditionID = &created.ID
	now := metav1.Now()
	dr.Status.LastSyncedTime = &now
	dr.Status.ObservedGeneration = dr.Generation
	r.setCondition(dr, bitbucketv1alpha1.ConditionTypeSynced, metav1.ConditionTrue,
		bitbucketv1alpha1.ReasonSyncSuccess, "Default reviewer condition created successfully")
	r.setCondition(dr, bitbucketv1alpha1.ConditionTypeReady, metav1.ConditionTrue,
		bitbucketv1alpha1.ReasonSyncSuccess, "Default reviewer condition is ready")
	if err := r.Status().Update(ctx, dr); err != nil {
		log.Error(err, "Failed to update status")
		return ctrl.Result{}, err
	}

	return ctrl.Result{RequeueAfter: nextRequeue}, nil
}

func (r *BitbucketDefaultReviewerReconciler) reconcileDelete(ctx context.Context, dr *bitbucketv1alpha1.BitbucketDefaultReviewer) (ctrl.Result, error) {
	log := logf.FromContext(ctx)

	if controllerutil.ContainsFinalizer(dr, bitbucketv1alpha1.FinalizerName) {
		var conditionID *int64
		if dr.Status.ConditionID != nil {
			conditionID = dr.Status.ConditionID
		} else {
			// Fallback: search conditions by matcher in case status was never persisted before deletion
			conditions, err := r.BitbucketClient.GetDefaultReviewerConditions(ctx, dr.Spec.ProjectKey, dr.Spec.RepositorySlug)
			if err != nil {
				log.Error(err, "Failed to list default reviewer conditions during deletion")
				return ctrl.Result{RequeueAfter: 10 * time.Second}, nil
			}
			for i := range conditions {
				c := conditions[i]
				if c.SourceMatcher.ID == dr.Spec.SourceMatcher.ID &&
					c.SourceMatcher.Type.ID == string(dr.Spec.SourceMatcher.Type) &&
					c.TargetMatcher.ID == dr.Spec.TargetMatcher.ID &&
					c.TargetMatcher.Type.ID == string(dr.Spec.TargetMatcher.Type) &&
					c.RequiredApprovals == dr.Spec.RequiredApprovals {
					id := c.ID
					conditionID = &id
					break
				}
			}
		}

		if conditionID != nil {
			log.Info("Deleting default reviewer condition from Bitbucket", "conditionID", *conditionID)
			if err := r.BitbucketClient.DeleteDefaultReviewerCondition(ctx,
				dr.Spec.ProjectKey, dr.Spec.RepositorySlug, *conditionID); err != nil {
				log.Error(err, "Failed to delete default reviewer condition from Bitbucket")
				r.setCondition(dr, bitbucketv1alpha1.ConditionTypeSynced, metav1.ConditionFalse,
					bitbucketv1alpha1.ReasonSyncFailed, fmt.Sprintf("Failed to delete condition: %v", err))
				if statusErr := r.Status().Update(ctx, dr); statusErr != nil {
					log.Error(statusErr, "Failed to update status")
				}
				return ctrl.Result{RequeueAfter: 10 * time.Second}, nil
			}
			log.Info("Successfully deleted default reviewer condition from Bitbucket", "conditionID", *conditionID)
		}

		controllerutil.RemoveFinalizer(dr, bitbucketv1alpha1.FinalizerName)
		if err := r.Update(ctx, dr); err != nil {
			return ctrl.Result{}, err
		}
	}

	return ctrl.Result{}, nil
}

// resolveReviewerGroups resolves reviewer group references to their Bitbucket IDs.
// Each ref.Name can be:
//  1. A BitbucketReviewerGroup CR metadata.name in the same namespace;
//  2. A BitbucketReviewerGroup CR spec.name (Bitbucket display name) in the same namespace;
//  3. An existing Bitbucket reviewer group name (looked up at repo level, then project level).
func (r *BitbucketDefaultReviewerReconciler) resolveReviewerGroups(ctx context.Context, dr *bitbucketv1alpha1.BitbucketDefaultReviewer) ([]int64, error) {
	var groupIDs []int64
	var cachedRGList *bitbucketv1alpha1.BitbucketReviewerGroupList

	for _, ref := range dr.Spec.ReviewerGroups {
		// 1. Try matching by BitbucketReviewerGroup CR metadata.name
		rg := &bitbucketv1alpha1.BitbucketReviewerGroup{}
		key := types.NamespacedName{
			Name:      ref.Name,
			Namespace: dr.Namespace,
		}
		if err := r.Get(ctx, key, rg); err == nil {
			id, err := extractReadyGroupID(rg, ref.Name)
			if err != nil {
				return nil, err
			}
			groupIDs = append(groupIDs, id)
			continue
		}

		// 2. Try matching by BitbucketReviewerGroup CR spec.name in the same namespace
		if cachedRGList == nil {
			cachedRGList = &bitbucketv1alpha1.BitbucketReviewerGroupList{}
			if err := r.List(ctx, cachedRGList, client.InNamespace(dr.Namespace)); err != nil {
				return nil, fmt.Errorf("failed to list BitbucketReviewerGroups: %w", err)
			}
		}
		var matchedCR *bitbucketv1alpha1.BitbucketReviewerGroup
		for i := range cachedRGList.Items {
			item := &cachedRGList.Items[i]
			if item.Spec.Name == ref.Name &&
				item.Spec.ProjectKey == dr.Spec.ProjectKey &&
				(item.Spec.RepositorySlug == "" || item.Spec.RepositorySlug == dr.Spec.RepositorySlug) {
				matchedCR = item
				break
			}
		}
		if matchedCR != nil {
			id, err := extractReadyGroupID(matchedCR, ref.Name)
			if err != nil {
				return nil, err
			}
			groupIDs = append(groupIDs, id)
			continue
		}

		// 3. Fallback: look up directly in Bitbucket by group name (repo-level first, then project-level)
		bbGroup, err := r.BitbucketClient.FindReviewerGroupByName(ctx, dr.Spec.ProjectKey, dr.Spec.RepositorySlug, ref.Name)
		if err != nil {
			return nil, fmt.Errorf("failed to look up reviewer group %q in Bitbucket repo: %w", ref.Name, err)
		}
		if bbGroup == nil {
			bbGroup, err = r.BitbucketClient.FindReviewerGroupByName(ctx, dr.Spec.ProjectKey, "", ref.Name)
			if err != nil {
				return nil, fmt.Errorf("failed to look up reviewer group %q in Bitbucket project: %w", ref.Name, err)
			}
		}
		if bbGroup == nil {
			return nil, fmt.Errorf("reviewer group %q not found as CR or in Bitbucket project %q", ref.Name, dr.Spec.ProjectKey)
		}
		groupIDs = append(groupIDs, bbGroup.ID)
	}

	return groupIDs, nil
}

func extractReadyGroupID(rg *bitbucketv1alpha1.BitbucketReviewerGroup, refName string) (int64, error) {
	if rg.Status.ReviewerGroupID == nil {
		return 0, fmt.Errorf("reviewer group %q is not yet synced with Bitbucket (no group ID)", refName)
	}
	readyCond := meta.FindStatusCondition(rg.Status.Conditions, bitbucketv1alpha1.ConditionTypeReady)
	if readyCond == nil || readyCond.Status != metav1.ConditionTrue {
		return 0, fmt.Errorf("reviewer group %q is not ready", refName)
	}
	return *rg.Status.ReviewerGroupID, nil
}

func (r *BitbucketDefaultReviewerReconciler) setCondition(dr *bitbucketv1alpha1.BitbucketDefaultReviewer, condType string, status metav1.ConditionStatus, reason, message string) {
	meta.SetStatusCondition(&dr.Status.Conditions, metav1.Condition{
		Type:               condType,
		Status:             status,
		ObservedGeneration: dr.Generation,
		Reason:             reason,
		Message:            message,
	})
}

// SetupWithManager sets up the controller with the Manager.
func (r *BitbucketDefaultReviewerReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&bitbucketv1alpha1.BitbucketDefaultReviewer{}).
		// Watch for changes in BitbucketReviewerGroup resources and enqueue
		// any BitbucketDefaultReviewer that references the changed group
		Watches(&bitbucketv1alpha1.BitbucketReviewerGroup{},
			handler.EnqueueRequestsFromMapFunc(r.findDefaultReviewersForReviewerGroup)).
		Named("bitbucketdefaultreviewer").
		Complete(r)
}

// findDefaultReviewersForReviewerGroup maps a BitbucketReviewerGroup to any
// BitbucketDefaultReviewer resources that reference it.
func (r *BitbucketDefaultReviewerReconciler) findDefaultReviewersForReviewerGroup(ctx context.Context, obj client.Object) []reconcile.Request {
	log := logf.FromContext(ctx)
	rg, ok := obj.(*bitbucketv1alpha1.BitbucketReviewerGroup)
	if !ok {
		return nil
	}

	// List all BitbucketDefaultReviewers in the same namespace
	drList := &bitbucketv1alpha1.BitbucketDefaultReviewerList{}
	if err := r.List(ctx, drList, client.InNamespace(rg.Namespace)); err != nil {
		log.Error(err, "Failed to list BitbucketDefaultReviewers")
		return nil
	}

	var requests []reconcile.Request
	for _, dr := range drList.Items {
		for _, ref := range dr.Spec.ReviewerGroups {
			if ref.Name == rg.Name || ref.Name == rg.Spec.Name {
				requests = append(requests, reconcile.Request{
					NamespacedName: types.NamespacedName{
						Name:      dr.Name,
						Namespace: dr.Namespace,
					},
				})
				break
			}
		}
	}

	return requests
}
