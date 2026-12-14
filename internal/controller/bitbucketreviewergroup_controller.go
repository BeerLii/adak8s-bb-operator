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
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	bitbucketv1alpha1 "github.com/ada/adak8s-bb-operator/api/v1alpha1"
	"github.com/ada/adak8s-bb-operator/internal/bitbucket"
)

const (
	requeueAfter = 5 * time.Minute
)

// BitbucketReviewerGroupReconciler reconciles a BitbucketReviewerGroup object
type BitbucketReviewerGroupReconciler struct {
	client.Client
	Scheme          *runtime.Scheme
	BitbucketClient *bitbucket.Client
}

// +kubebuilder:rbac:groups=bitbucket.ada.com,resources=bitbucketreviewergroups,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=bitbucket.ada.com,resources=bitbucketreviewergroups/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=bitbucket.ada.com,resources=bitbucketreviewergroups/finalizers,verbs=update
// +kubebuilder:rbac:groups="",resources=secrets,verbs=get;list;watch

// Reconcile handles the reconciliation loop for BitbucketReviewerGroup resources.
func (r *BitbucketReviewerGroupReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	log := logf.FromContext(ctx)

	// Fetch the BitbucketReviewerGroup instance
	reviewerGroup := &bitbucketv1alpha1.BitbucketReviewerGroup{}
	if err := r.Get(ctx, req.NamespacedName, reviewerGroup); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}

	log.Info("Reconciling BitbucketReviewerGroup",
		"name", reviewerGroup.Name,
		"projectKey", reviewerGroup.Spec.ProjectKey,
		"groupName", reviewerGroup.Spec.Name,
	)

	// Handle deletion
	if !reviewerGroup.DeletionTimestamp.IsZero() {
		return r.reconcileDelete(ctx, reviewerGroup)
	}

	// Add finalizer if it doesn't exist
	if !controllerutil.ContainsFinalizer(reviewerGroup, bitbucketv1alpha1.FinalizerName) {
		controllerutil.AddFinalizer(reviewerGroup, bitbucketv1alpha1.FinalizerName)
		if err := r.Update(ctx, reviewerGroup); err != nil {
			return ctrl.Result{}, err
		}
		return ctrl.Result{Requeue: true}, nil
	}

	// Reconcile the reviewer group
	return r.reconcileNormal(ctx, reviewerGroup)
}

func (r *BitbucketReviewerGroupReconciler) reconcileNormal(ctx context.Context, rg *bitbucketv1alpha1.BitbucketReviewerGroup) (ctrl.Result, error) {
	log := logf.FromContext(ctx)

	// Validate users against Bitbucket project permissions; skip unauthorized users
	// so authorized members can still be synced.
	validated, err := validateUsersProjectPermission(ctx, r.BitbucketClient, rg.Spec.ProjectKey, rg.Spec.RepositorySlug, rg.Spec.Users)
	if err != nil {
		log.Error(err, "Failed to validate user project permissions")
		r.setCondition(rg, bitbucketv1alpha1.ConditionTypeSynced, metav1.ConditionFalse,
			bitbucketv1alpha1.ReasonSyncFailed, fmt.Sprintf("Failed to validate user permissions: %v", err))
		if statusErr := r.Status().Update(ctx, rg); statusErr != nil {
			log.Error(statusErr, "Failed to update status")
		}
		return ctrl.Result{RequeueAfter: 30 * time.Second}, nil
	}

	rg.Status.SyncedUsers = validated.ValidUsernames
	rg.Status.SkippedUsers = validated.SkippedUsers
	meta.SetStatusCondition(&rg.Status.Conditions, usersValidatedCondition(rg.Generation, validated.SkippedUsers))
	if len(validated.SkippedUsers) > 0 {
		log.Info("Skipped users without Bitbucket project permission", "skippedCount", len(validated.SkippedUsers))
	}

	// Build the desired reviewer group with only authorized users (including Bitbucket user ID)
	desiredUsers := make([]bitbucket.ReviewerUser, 0, len(validated.ValidUsers))
	for _, user := range validated.ValidUsers {
		desiredUsers = append(desiredUsers, bitbucket.ReviewerUser{
			ID:   user.ID,
			Name: user.Name,
		})
	}
	desiredGroup := &bitbucket.ReviewerGroup{
		Name:  rg.Spec.Name,
		Users: desiredUsers,
	}

	nextRequeue := requeueAfter
	if len(validated.SkippedUsers) > 0 {
		nextRequeue = skippedUsersRequeueAfter
	}

	// Check if the group already exists in Bitbucket by stored ID
	if rg.Status.ReviewerGroupID != nil {
		existingGroup, err := r.BitbucketClient.GetReviewerGroup(ctx, rg.Spec.ProjectKey, rg.Spec.RepositorySlug, *rg.Status.ReviewerGroupID)
		if err != nil {
			log.Error(err, "Failed to get reviewer group from Bitbucket")
			r.setCondition(rg, bitbucketv1alpha1.ConditionTypeSynced, metav1.ConditionFalse,
				bitbucketv1alpha1.ReasonSyncFailed, fmt.Sprintf("Failed to get reviewer group: %v", err))
			if statusErr := r.Status().Update(ctx, rg); statusErr != nil {
				log.Error(statusErr, "Failed to update status")
			}
			return ctrl.Result{RequeueAfter: 30 * time.Second}, nil
		}

		if existingGroup == nil {
			// Group was deleted externally; clear ID and check by name before recreating
			log.Info("Reviewer group was not found by ID, checking by name")
			rg.Status.ReviewerGroupID = nil
		} else {
			return r.updateExistingGroup(ctx, rg, existingGroup.ID, desiredGroup, nextRequeue)
		}
	}

	// Look up by name: if the tenant's group already exists in Bitbucket, adopt it
	// instead of creating a duplicate, and only sync its users.
	existingByName, err := r.BitbucketClient.FindReviewerGroupByName(ctx, rg.Spec.ProjectKey, rg.Spec.RepositorySlug, rg.Spec.Name)
	if err != nil {
		log.Error(err, "Failed to list reviewer groups from Bitbucket")
		r.setCondition(rg, bitbucketv1alpha1.ConditionTypeSynced, metav1.ConditionFalse,
			bitbucketv1alpha1.ReasonSyncFailed, fmt.Sprintf("Failed to look up reviewer group: %v", err))
		if statusErr := r.Status().Update(ctx, rg); statusErr != nil {
			log.Error(statusErr, "Failed to update status")
		}
		return ctrl.Result{RequeueAfter: 30 * time.Second}, nil
	}

	if existingByName != nil {
		log.Info("Found existing reviewer group in Bitbucket, adopting and syncing users",
			"groupID", existingByName.ID, "groupName", existingByName.Name)
		rg.Status.ReviewerGroupID = &existingByName.ID
		rg.Status.Adopted = true
		if len(desiredUsers) == 0 {
			log.Info("Skipping reviewer group user sync: Bitbucket requires at least 1 authorized user in a reviewer group")
			r.setCondition(rg, bitbucketv1alpha1.ConditionTypeSynced, metav1.ConditionFalse,
				bitbucketv1alpha1.ReasonMissingProjectPermission,
				"Adopted existing group, but cannot sync 0 users: Bitbucket requires at least 1 authorized user")
			r.setCondition(rg, bitbucketv1alpha1.ConditionTypeReady, metav1.ConditionTrue,
				bitbucketv1alpha1.ReasonSyncSuccess, "Existing reviewer group adopted")
			if statusErr := r.Status().Update(ctx, rg); statusErr != nil {
				log.Error(statusErr, "Failed to update status")
			}
			return ctrl.Result{RequeueAfter: nextRequeue}, nil
		}
		return r.updateExistingGroup(ctx, rg, existingByName.ID, desiredGroup, nextRequeue)
	}

	// Bitbucket Data Center rejects creating a reviewer group with 0 users (EmptyReviewerGroupException).
	if len(desiredUsers) == 0 {
		log.Info("Deferring reviewer group creation: Bitbucket requires at least 1 authorized user")
		r.setCondition(rg, bitbucketv1alpha1.ConditionTypeSynced, metav1.ConditionFalse,
			bitbucketv1alpha1.ReasonMissingProjectPermission,
			"Waiting for at least 1 user with Bitbucket project permission before creating reviewer group")
		r.setCondition(rg, bitbucketv1alpha1.ConditionTypeReady, metav1.ConditionFalse,
			bitbucketv1alpha1.ReasonMissingProjectPermission,
			"Reviewer group requires at least 1 authorized user")
		if statusErr := r.Status().Update(ctx, rg); statusErr != nil {
			log.Error(statusErr, "Failed to update status")
		}
		return ctrl.Result{RequeueAfter: nextRequeue}, nil
	}

	// Group does not exist in Bitbucket: create it
	created, err := r.BitbucketClient.CreateReviewerGroup(ctx, rg.Spec.ProjectKey, rg.Spec.RepositorySlug, desiredGroup)
	if err != nil {
		log.Error(err, "Failed to create reviewer group in Bitbucket")
		r.setCondition(rg, bitbucketv1alpha1.ConditionTypeSynced, metav1.ConditionFalse,
			bitbucketv1alpha1.ReasonSyncFailed, fmt.Sprintf("Failed to create reviewer group: %v", err))
		if statusErr := r.Status().Update(ctx, rg); statusErr != nil {
			log.Error(statusErr, "Failed to update status")
		}
		return ctrl.Result{RequeueAfter: 30 * time.Second}, nil
	}

	log.Info("Successfully created reviewer group", "groupID", created.ID)
	rg.Status.ReviewerGroupID = &created.ID
	rg.Status.Adopted = false
	now := metav1.Now()
	rg.Status.LastSyncedTime = &now
	rg.Status.ObservedGeneration = rg.Generation
	r.setCondition(rg, bitbucketv1alpha1.ConditionTypeSynced, metav1.ConditionTrue,
		bitbucketv1alpha1.ReasonSyncSuccess, "Reviewer group created successfully")
	r.setCondition(rg, bitbucketv1alpha1.ConditionTypeReady, metav1.ConditionTrue,
		bitbucketv1alpha1.ReasonSyncSuccess, "Reviewer group is ready")
	if err := r.Status().Update(ctx, rg); err != nil {
		log.Error(err, "Failed to update status")
		return ctrl.Result{}, err
	}

	return ctrl.Result{RequeueAfter: nextRequeue}, nil
}

func (r *BitbucketReviewerGroupReconciler) updateExistingGroup(
	ctx context.Context,
	rg *bitbucketv1alpha1.BitbucketReviewerGroup,
	groupID int64,
	desiredGroup *bitbucket.ReviewerGroup,
	nextRequeue time.Duration,
) (ctrl.Result, error) {
	log := logf.FromContext(ctx)

	desiredGroup.ID = groupID
	if _, err := r.BitbucketClient.UpdateReviewerGroup(ctx, rg.Spec.ProjectKey, rg.Spec.RepositorySlug, groupID, desiredGroup); err != nil {
		log.Error(err, "Failed to update reviewer group in Bitbucket")
		r.setCondition(rg, bitbucketv1alpha1.ConditionTypeSynced, metav1.ConditionFalse,
			bitbucketv1alpha1.ReasonSyncFailed, fmt.Sprintf("Failed to update reviewer group: %v", err))
		if statusErr := r.Status().Update(ctx, rg); statusErr != nil {
			log.Error(statusErr, "Failed to update status")
		}
		return ctrl.Result{RequeueAfter: 30 * time.Second}, nil
	}

	log.Info("Successfully synced reviewer group", "groupID", groupID)
	now := metav1.Now()
	rg.Status.LastSyncedTime = &now
	rg.Status.ObservedGeneration = rg.Generation
	r.setCondition(rg, bitbucketv1alpha1.ConditionTypeSynced, metav1.ConditionTrue,
		bitbucketv1alpha1.ReasonSyncSuccess, "Reviewer group synced successfully")
	r.setCondition(rg, bitbucketv1alpha1.ConditionTypeReady, metav1.ConditionTrue,
		bitbucketv1alpha1.ReasonSyncSuccess, "Reviewer group is ready")
	if err := r.Status().Update(ctx, rg); err != nil {
		log.Error(err, "Failed to update status")
		return ctrl.Result{}, err
	}
	return ctrl.Result{RequeueAfter: nextRequeue}, nil
}

func (r *BitbucketReviewerGroupReconciler) reconcileDelete(ctx context.Context, rg *bitbucketv1alpha1.BitbucketReviewerGroup) (ctrl.Result, error) {
	log := logf.FromContext(ctx)

	if controllerutil.ContainsFinalizer(rg, bitbucketv1alpha1.FinalizerName) {
		shouldDelete := rg.Spec.DeletionPolicy != bitbucketv1alpha1.DeletionPolicyRetain

		if shouldDelete {
			var groupID *int64
			if rg.Status.ReviewerGroupID != nil {
				groupID = rg.Status.ReviewerGroupID
			} else {
				// Fallback: look up by name in case status was never persisted before deletion
				existing, err := r.BitbucketClient.FindReviewerGroupByName(ctx, rg.Spec.ProjectKey, rg.Spec.RepositorySlug, rg.Spec.Name)
				if err != nil {
					log.Error(err, "Failed to look up reviewer group by name during deletion")
					return ctrl.Result{RequeueAfter: 10 * time.Second}, nil
				}
				if existing != nil {
					groupID = &existing.ID
				}
			}

			if groupID != nil {
				log.Info("Deleting reviewer group from Bitbucket", "groupID", *groupID)
				if err := r.BitbucketClient.DeleteReviewerGroup(ctx, rg.Spec.ProjectKey, rg.Spec.RepositorySlug, *groupID); err != nil {
					log.Error(err, "Failed to delete reviewer group from Bitbucket")
					r.setCondition(rg, bitbucketv1alpha1.ConditionTypeSynced, metav1.ConditionFalse,
						bitbucketv1alpha1.ReasonSyncFailed, fmt.Sprintf("Failed to delete reviewer group: %v", err))
					if statusErr := r.Status().Update(ctx, rg); statusErr != nil {
						log.Error(statusErr, "Failed to update status")
					}
					return ctrl.Result{RequeueAfter: 10 * time.Second}, nil
				}
				log.Info("Successfully deleted reviewer group from Bitbucket", "groupID", *groupID)
			}
		} else if rg.Status.ReviewerGroupID != nil {
			log.Info("Retaining Bitbucket reviewer group on CR deletion due to deletionPolicy=Retain",
				"groupID", *rg.Status.ReviewerGroupID)
		}

		// Remove finalizer
		controllerutil.RemoveFinalizer(rg, bitbucketv1alpha1.FinalizerName)
		if err := r.Update(ctx, rg); err != nil {
			return ctrl.Result{}, err
		}
	}

	return ctrl.Result{}, nil
}

func (r *BitbucketReviewerGroupReconciler) setCondition(rg *bitbucketv1alpha1.BitbucketReviewerGroup, condType string, status metav1.ConditionStatus, reason, message string) {
	meta.SetStatusCondition(&rg.Status.Conditions, metav1.Condition{
		Type:               condType,
		Status:             status,
		ObservedGeneration: rg.Generation,
		Reason:             reason,
		Message:            message,
	})
}

// SetupWithManager sets up the controller with the Manager.
func (r *BitbucketReviewerGroupReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&bitbucketv1alpha1.BitbucketReviewerGroup{}).
		Named("bitbucketreviewergroup").
		Complete(r)
}
