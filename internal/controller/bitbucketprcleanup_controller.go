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
	"hash/fnv"
	"os"
	"regexp"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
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

const (
	labelPRCleanupName      = "bitbucket.ada.com/pr-cleanup-name"
	labelPRCleanupNamespace = "bitbucket.ada.com/pr-cleanup-namespace"

	defaultTTLSecondsAfterFinished    int32 = 86400
	defaultSuccessfulJobsHistoryLimit int32 = 3
	defaultFailedJobsHistoryLimit     int32 = 3
)

// BitbucketPRCleanupReconciler reconciles a BitbucketPRCleanup object by managing a Kubernetes CronJob.
type BitbucketPRCleanupReconciler struct {
	client.Client
	Scheme          *runtime.Scheme
	BitbucketClient *bitbucket.Client
}

// +kubebuilder:rbac:groups=bitbucket.ada.com,resources=bitbucketprcleanups,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=bitbucket.ada.com,resources=bitbucketprcleanups/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=bitbucket.ada.com,resources=bitbucketprcleanups/finalizers,verbs=update
// +kubebuilder:rbac:groups=batch,resources=cronjobs,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups="",resources=pods,verbs=get

// Reconcile ensures a Kubernetes CronJob is configured and kept in sync with the BitbucketPRCleanup policy.
func (r *BitbucketPRCleanupReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	log := logf.FromContext(ctx)

	policy := &bitbucketv1alpha1.BitbucketPRCleanup{}
	if err := r.Get(ctx, req.NamespacedName, policy); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}

	if !policy.DeletionTimestamp.IsZero() {
		return r.reconcileDelete(ctx, policy)
	}

	if !controllerutil.ContainsFinalizer(policy, bitbucketv1alpha1.FinalizerName) {
		controllerutil.AddFinalizer(policy, bitbucketv1alpha1.FinalizerName)
		if err := r.Update(ctx, policy); err != nil {
			return ctrl.Result{}, err
		}
	}

	// Validate policy fields before creating/updating CronJob
	if err := validateCleanupPolicy(policy); err != nil {
		log.Error(err, "Invalid BitbucketPRCleanup specification")
		setPRCleanupCondition(policy, bitbucketv1alpha1.ConditionTypeReady, metav1.ConditionFalse,
			bitbucketv1alpha1.ReasonSyncFailed, err.Error())
		if statusErr := r.Status().Update(ctx, policy); statusErr != nil {
			log.Error(statusErr, "Failed to update status")
		}
		return ctrl.Result{}, nil
	}

	cjNamespace := operatorNamespace(policy.Namespace)
	cjName := cronJobNameForPolicy(policy.Namespace, policy.Name)

	podTemplate, err := r.resolveRunnerPodConfig(ctx, cjNamespace)
	if err != nil {
		log.Error(err, "Failed to resolve operator pod configuration for cleanup CronJob")
		setPRCleanupCondition(policy, bitbucketv1alpha1.ConditionTypeReady, metav1.ConditionFalse,
			bitbucketv1alpha1.ReasonSyncFailed, fmt.Sprintf("Failed to resolve runner configuration: %v", err))
		if statusErr := r.Status().Update(ctx, policy); statusErr != nil {
			log.Error(statusErr, "Failed to update status")
		}
		return ctrl.Result{}, err
	}

	cj := &batchv1.CronJob{
		ObjectMeta: metav1.ObjectMeta{
			Name:      cjName,
			Namespace: cjNamespace,
		},
	}

	opResult, err := controllerutil.CreateOrUpdate(ctx, r.Client, cj, func() error {
		if cj.Labels == nil {
			cj.Labels = map[string]string{}
		}
		cj.Labels[labelPRCleanupName] = policy.Name
		cj.Labels[labelPRCleanupNamespace] = policy.Namespace
		cj.Labels["app.kubernetes.io/managed-by"] = "adak8s-bb-operator"

		if cjNamespace == policy.Namespace {
			if err := controllerutil.SetControllerReference(policy, cj, r.Scheme); err != nil {
				return err
			}
		}

		ttl := defaultTTLSecondsAfterFinished
		if policy.Spec.TTLSecondsAfterFinished != nil {
			ttl = *policy.Spec.TTLSecondsAfterFinished
		}
		successLimit := defaultSuccessfulJobsHistoryLimit
		if policy.Spec.SuccessfulJobsHistoryLimit != nil {
			successLimit = *policy.Spec.SuccessfulJobsHistoryLimit
		}
		failedLimit := defaultFailedJobsHistoryLimit
		if policy.Spec.FailedJobsHistoryLimit != nil {
			failedLimit = *policy.Spec.FailedJobsHistoryLimit
		}
		suspend := policy.Spec.Suspend

		cj.Spec.Schedule = policy.Spec.Schedule
		cj.Spec.TimeZone = policy.Spec.TimeZone
		cj.Spec.Suspend = &suspend
		cj.Spec.ConcurrencyPolicy = batchv1.ForbidConcurrent
		cj.Spec.SuccessfulJobsHistoryLimit = &successLimit
		cj.Spec.FailedJobsHistoryLimit = &failedLimit

		cj.Spec.JobTemplate.ObjectMeta.Labels = map[string]string{
			labelPRCleanupName:      policy.Name,
			labelPRCleanupNamespace: policy.Namespace,
		}
		cj.Spec.JobTemplate.Spec.TTLSecondsAfterFinished = &ttl
		cj.Spec.JobTemplate.Spec.Template.ObjectMeta.Labels = map[string]string{
			labelPRCleanupName:      policy.Name,
			labelPRCleanupNamespace: policy.Namespace,
		}
		cj.Spec.JobTemplate.Spec.Template.Spec = corev1.PodSpec{
			RestartPolicy:      corev1.RestartPolicyOnFailure,
			ServiceAccountName: podTemplate.ServiceAccountName,
			ImagePullSecrets:   podTemplate.ImagePullSecrets,
			SecurityContext:    podTemplate.PodSecurityContext,
			Containers: []corev1.Container{
				{
					Name:            "pr-cleanup",
					Image:           podTemplate.Image,
					ImagePullPolicy: podTemplate.ImagePullPolicy,
					Command:         []string{"/manager"},
					Args: []string{
						"--pr-cleanup-once",
						"--pr-cleanup-namespace=" + policy.Namespace,
						"--pr-cleanup-name=" + policy.Name,
					},
					EnvFrom:         podTemplate.EnvFrom,
					Resources:       podTemplate.Resources,
					SecurityContext: podTemplate.SecurityContext,
				},
			},
		}
		return nil
	})
	if err != nil {
		log.Error(err, "Failed to reconcile CronJob for BitbucketPRCleanup", "cronJob", cjName)
		setPRCleanupCondition(policy, bitbucketv1alpha1.ConditionTypeReady, metav1.ConditionFalse,
			bitbucketv1alpha1.ReasonSyncFailed, fmt.Sprintf("Failed to reconcile CronJob: %v", err))
		if statusErr := r.Status().Update(ctx, policy); statusErr != nil {
			log.Error(statusErr, "Failed to update status")
		}
		return ctrl.Result{}, err
	}

	log.Info("Reconciled CronJob for BitbucketPRCleanup",
		"cronJob", cjName, "namespace", cjNamespace, "operation", opResult)

	policy.Status.CronJobName = cj.Name
	policy.Status.CronJobNamespace = cj.Namespace
	policy.Status.LastScheduleTime = cj.Status.LastScheduleTime
	policy.Status.LastSuccessfulTime = cj.Status.LastSuccessfulTime
	policy.Status.ObservedGeneration = policy.Generation

	readyMsg := fmt.Sprintf("CronJob %s/%s configured with schedule %q", cj.Namespace, cj.Name, policy.Spec.Schedule)
	if policy.Spec.Suspend {
		readyMsg = fmt.Sprintf("CronJob %s/%s is suspended", cj.Namespace, cj.Name)
	}
	setPRCleanupCondition(policy, bitbucketv1alpha1.ConditionTypeReady, metav1.ConditionTrue,
		bitbucketv1alpha1.ReasonSyncSuccess, readyMsg)

	if err := r.Status().Update(ctx, policy); err != nil {
		log.Error(err, "Failed to update BitbucketPRCleanup status")
		return ctrl.Result{}, err
	}

	return ctrl.Result{}, nil
}

func (r *BitbucketPRCleanupReconciler) reconcileDelete(ctx context.Context, policy *bitbucketv1alpha1.BitbucketPRCleanup) (ctrl.Result, error) {
	log := logf.FromContext(ctx)

	if controllerutil.ContainsFinalizer(policy, bitbucketv1alpha1.FinalizerName) {
		cjNamespace := policy.Status.CronJobNamespace
		if cjNamespace == "" {
			cjNamespace = operatorNamespace(policy.Namespace)
		}
		cjName := policy.Status.CronJobName
		if cjName == "" {
			cjName = cronJobNameForPolicy(policy.Namespace, policy.Name)
		}

		cj := &batchv1.CronJob{
			ObjectMeta: metav1.ObjectMeta{
				Name:      cjName,
				Namespace: cjNamespace,
			},
		}
		if err := r.Delete(ctx, cj); err != nil && !apierrors.IsNotFound(err) {
			log.Error(err, "Failed to delete managed CronJob", "cronJob", cjName, "namespace", cjNamespace)
			return ctrl.Result{}, err
		}
		log.Info("Deleted managed CronJob", "cronJob", cjName, "namespace", cjNamespace)

		controllerutil.RemoveFinalizer(policy, bitbucketv1alpha1.FinalizerName)
		if err := r.Update(ctx, policy); err != nil {
			return ctrl.Result{}, err
		}
	}

	return ctrl.Result{}, nil
}

type runnerPodConfig struct {
	Image              string
	ImagePullPolicy    corev1.PullPolicy
	ImagePullSecrets   []corev1.LocalObjectReference
	ServiceAccountName string
	EnvFrom            []corev1.EnvFromSource
	Resources          corev1.ResourceRequirements
	PodSecurityContext *corev1.PodSecurityContext
	SecurityContext    *corev1.SecurityContext
}

func (r *BitbucketPRCleanupReconciler) resolveRunnerPodConfig(ctx context.Context, podNS string) (*runnerPodConfig, error) {
	cfg := &runnerPodConfig{
		Image:           "controller:latest",
		ImagePullPolicy: corev1.PullIfNotPresent,
	}

	podName := os.Getenv("POD_NAME")
	if podName == "" || podNS == "" {
		return cfg, nil
	}

	pod := &corev1.Pod{}
	if err := r.Get(ctx, types.NamespacedName{Namespace: podNS, Name: podName}, pod); err != nil {
		return nil, err
	}

	cfg.ServiceAccountName = pod.Spec.ServiceAccountName
	cfg.ImagePullSecrets = pod.Spec.ImagePullSecrets
	cfg.PodSecurityContext = pod.Spec.SecurityContext

	for _, c := range pod.Spec.Containers {
		if c.Name == "manager" || len(pod.Spec.Containers) == 1 {
			cfg.Image = c.Image
			cfg.ImagePullPolicy = c.ImagePullPolicy
			cfg.EnvFrom = c.EnvFrom
			cfg.Resources = c.Resources
			cfg.SecurityContext = c.SecurityContext
			break
		}
	}

	return cfg, nil
}

func validateCleanupPolicy(policy *bitbucketv1alpha1.BitbucketPRCleanup) error {
	if _, err := parseCleanupDuration(policy.Spec.MaxAge); err != nil {
		return fmt.Errorf("invalid maxAge %q: %w", policy.Spec.MaxAge, err)
	}
	if policy.Spec.BranchMaxAge != "" {
		if _, err := parseCleanupDuration(policy.Spec.BranchMaxAge); err != nil {
			return fmt.Errorf("invalid branchMaxAge %q: %w", policy.Spec.BranchMaxAge, err)
		}
	}
	if policy.Spec.MatchType == bitbucketv1alpha1.BranchMatchRegex {
		if _, err := regexp.Compile(policy.Spec.SourceBranchPattern); err != nil {
			return fmt.Errorf("invalid regex %q: %w", policy.Spec.SourceBranchPattern, err)
		}
	}
	return nil
}

func operatorNamespace(fallback string) string {
	if ns := os.Getenv("POD_NAMESPACE"); ns != "" {
		return ns
	}
	return fallback
}

// cronJobNameForPolicy builds a deterministic CronJob name within Kubernetes' 52-character limit.
func cronJobNameForPolicy(namespace, name string) string {
	base := fmt.Sprintf("pr-cleanup-%s-%s", namespace, name)
	if len(base) <= 52 {
		return base
	}
	h := fnv.New32a()
	_, _ = h.Write([]byte(namespace + "/" + name))
	suffix := fmt.Sprintf("-%08x", h.Sum32())
	return base[:52-len(suffix)] + suffix
}

func (r *BitbucketPRCleanupReconciler) findPolicyForCronJob(_ context.Context, obj client.Object) []reconcile.Request {
	labels := obj.GetLabels()
	if labels == nil {
		return nil
	}
	name := labels[labelPRCleanupName]
	ns := labels[labelPRCleanupNamespace]
	if name == "" || ns == "" {
		return nil
	}
	return []reconcile.Request{
		{
			NamespacedName: types.NamespacedName{
				Name:      name,
				Namespace: ns,
			},
		},
	}
}

// SetupWithManager sets up the controller with the Manager.
func (r *BitbucketPRCleanupReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&bitbucketv1alpha1.BitbucketPRCleanup{}).
		Watches(&batchv1.CronJob{}, handler.EnqueueRequestsFromMapFunc(r.findPolicyForCronJob)).
		Named("bitbucketprcleanup").
		Complete(r)
}
