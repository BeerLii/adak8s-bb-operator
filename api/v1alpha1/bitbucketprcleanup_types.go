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

package v1alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
)

// BranchMatchType defines how sourceBranchPattern is matched against PR source branches.
// +kubebuilder:validation:Enum=Contains;Prefix;Glob;Regex
type BranchMatchType string

const (
	// BranchMatchContains matches if the source branch name contains sourceBranchPattern.
	BranchMatchContains BranchMatchType = "Contains"
	// BranchMatchPrefix matches if the source branch name starts with sourceBranchPattern.
	BranchMatchPrefix BranchMatchType = "Prefix"
	// BranchMatchGlob matches using glob wildcards (* within a path segment, ** across segments, ? single char).
	BranchMatchGlob BranchMatchType = "Glob"
	// BranchMatchRegex matches if the source branch name matches sourceBranchPattern as a regular expression.
	BranchMatchRegex BranchMatchType = "Regex"
)

// PRAgeBasis defines which timestamp on a PR is used to calculate its age.
// +kubebuilder:validation:Enum=UpdatedDate;CreatedDate
type PRAgeBasis string

const (
	// PRAgeBasisUpdatedDate measures age from the PR's last updated timestamp.
	PRAgeBasisUpdatedDate PRAgeBasis = "UpdatedDate"
	// PRAgeBasisCreatedDate measures age from the PR's creation timestamp.
	PRAgeBasisCreatedDate PRAgeBasis = "CreatedDate"
)

// PRCleanupAction defines the action taken on matched pull requests.
// +kubebuilder:validation:Enum=Decline;DeclineAndDeleteBranch
type PRCleanupAction string

const (
	// PRCleanupActionDecline declines (closes) the matched PR in Bitbucket.
	PRCleanupActionDecline PRCleanupAction = "Decline"
	// PRCleanupActionDeclineAndDeleteBranch declines the matched PR and deletes its source branch
	// when the source branch resides in the same repository.
	PRCleanupActionDeclineAndDeleteBranch PRCleanupAction = "DeclineAndDeleteBranch"
)

// BitbucketPRCleanupSpec defines the desired state of BitbucketPRCleanup.
type BitbucketPRCleanupSpec struct {
	// projectKey is the Bitbucket project key.
	// +kubebuilder:validation:Required
	// +kubebuilder:validation:MinLength=1
	ProjectKey string `json:"projectKey"`

	// repositorySlug is the Bitbucket repository slug.
	// +kubebuilder:validation:Required
	// +kubebuilder:validation:MinLength=1
	RepositorySlug string `json:"repositorySlug"`

	// sourceBranchPattern is the pattern (for example, a tenant identifier) used to match
	// a PR's source branch name.
	// +kubebuilder:validation:Required
	// +kubebuilder:validation:MinLength=1
	SourceBranchPattern string `json:"sourceBranchPattern"`

	// matchType specifies how sourceBranchPattern is matched against the PR source branch.
	// Defaults to "Contains".
	// +kubebuilder:default=Contains
	// +optional
	MatchType BranchMatchType `json:"matchType,omitempty"`

	// maxAge defines how old a PR must be before it is cleaned up (e.g. "7d", "168h", "30m").
	// Supports day suffix "d" as well as standard Go duration units ("h", "m", "s").
	// +kubebuilder:validation:Required
	// +kubebuilder:validation:MinLength=2
	MaxAge string `json:"maxAge"`

	// ageBasis defines whether maxAge is measured from UpdatedDate (default) or CreatedDate.
	// +kubebuilder:default=UpdatedDate
	// +optional
	AgeBasis PRAgeBasis `json:"ageBasis,omitempty"`

	// action defines the cleanup action to perform on matched PRs.
	// Defaults to "Decline".
	// +kubebuilder:default=Decline
	// +optional
	Action PRCleanupAction `json:"action,omitempty"`

	// comment is an optional comment posted to the PR before declining it.
	// +optional
	Comment string `json:"comment,omitempty"`

	// schedule is a Cron expression defining when the cleanup Job runs (e.g. "0 2 * * *" for daily at 02:00,
	// or "0 * * * *" for hourly).
	// +kubebuilder:validation:Required
	// +kubebuilder:validation:MinLength=1
	Schedule string `json:"schedule"`

	// timeZone is the optional time zone name for the schedule (e.g. "Asia/Shanghai", "UTC").
	// +optional
	TimeZone *string `json:"timeZone,omitempty"`

	// ttlSecondsAfterFinished defines how long (in seconds) a finished cleanup Job and its Pod
	// are retained before Kubernetes automatically deletes them. Defaults to 86400 (24 hours).
	// +kubebuilder:validation:Minimum=0
	// +kubebuilder:default=86400
	// +optional
	TTLSecondsAfterFinished *int32 `json:"ttlSecondsAfterFinished,omitempty"`

	// successfulJobsHistoryLimit is the number of successful finished Jobs to retain. Defaults to 3.
	// +kubebuilder:validation:Minimum=0
	// +kubebuilder:default=3
	// +optional
	SuccessfulJobsHistoryLimit *int32 `json:"successfulJobsHistoryLimit,omitempty"`

	// failedJobsHistoryLimit is the number of failed finished Jobs to retain. Defaults to 3.
	// +kubebuilder:validation:Minimum=0
	// +kubebuilder:default=3
	// +optional
	FailedJobsHistoryLimit *int32 `json:"failedJobsHistoryLimit,omitempty"`

	// dryRun, when true, only reports matched PRs in status and Job logs without declining them or deleting branches.
	// +optional
	DryRun bool `json:"dryRun,omitempty"`

	// cleanupOrphanBranches, when true, also scans repository branches matching sourceBranchPattern
	// that have no remaining OPEN pull request and are older than branchMaxAge (or maxAge), and deletes them.
	// +optional
	CleanupOrphanBranches bool `json:"cleanupOrphanBranches,omitempty"`

	// branchMaxAge defines how old an orphan branch's latest commit must be before deletion
	// (e.g. "7d", "168h"). Defaults to maxAge if omitted.
	// +optional
	BranchMaxAge string `json:"branchMaxAge,omitempty"`

	// suspend pauses scheduled cleanup Jobs when set to true.
	// +optional
	Suspend bool `json:"suspend,omitempty"`
}

// CleanedPRSummary records a PR that was cleaned (or matched in dryRun mode).
type CleanedPRSummary struct {
	// id is the Bitbucket pull request ID.
	ID int64 `json:"id"`

	// title is the pull request title.
	Title string `json:"title,omitempty"`

	// sourceBranch is the display name of the PR's source branch.
	SourceBranch string `json:"sourceBranch"`

	// action describes the action taken (e.g. "Declined", "DeclinedAndBranchDeleted", "DryRunMatched").
	Action string `json:"action"`

	// cleanedAt is the timestamp when this PR was processed.
	CleanedAt metav1.Time `json:"cleanedAt"`
}

// CleanedBranchSummary records an orphan branch that was deleted (or matched in dryRun mode).
type CleanedBranchSummary struct {
	// name is the branch display name.
	Name string `json:"name"`

	// latestCommit is the latest commit hash on the branch.
	LatestCommit string `json:"latestCommit,omitempty"`

	// action describes the action taken (e.g. "Deleted", "DryRunMatched").
	Action string `json:"action"`

	// cleanedAt is the timestamp when this branch was processed.
	CleanedAt metav1.Time `json:"cleanedAt"`
}

// BitbucketPRCleanupStatus defines the observed state of BitbucketPRCleanup.
type BitbucketPRCleanupStatus struct {
	// cronJobName is the name of the managed Kubernetes CronJob.
	// +optional
	CronJobName string `json:"cronJobName,omitempty"`

	// cronJobNamespace is the namespace where the managed CronJob runs.
	// +optional
	CronJobNamespace string `json:"cronJobNamespace,omitempty"`

	// lastScheduleTime is the last time the CronJob scheduled a cleanup Job.
	// +optional
	LastScheduleTime *metav1.Time `json:"lastScheduleTime,omitempty"`

	// lastSuccessfulTime is the last time a cleanup Job completed successfully.
	// +optional
	LastSuccessfulTime *metav1.Time `json:"lastSuccessfulTime,omitempty"`

	// lastScanTime is the timestamp of the most recent repository PR scan.
	// +optional
	LastScanTime *metav1.Time `json:"lastScanTime,omitempty"`

	// scannedPRCount is the total number of open PRs inspected during the last scan.
	// +optional
	ScannedPRCount int `json:"scannedPRCount,omitempty"`

	// matchedPRCount is the number of open PRs matching the policy in the last scan.
	// +optional
	MatchedPRCount int `json:"matchedPRCount,omitempty"`

	// cleanedPRCount is the cumulative number of PRs declined by this policy.
	// +optional
	CleanedPRCount int64 `json:"cleanedPRCount,omitempty"`

	// lastCleanedPRs lists the most recently cleaned (or dry-run matched) PRs (capped at 20).
	// +optional
	LastCleanedPRs []CleanedPRSummary `json:"lastCleanedPRs,omitempty"`

	// scannedBranchCount is the total number of branches inspected during the last orphan branch scan.
	// +optional
	ScannedBranchCount int `json:"scannedBranchCount,omitempty"`

	// matchedBranchCount is the number of orphan branches matching the policy in the last scan.
	// +optional
	MatchedBranchCount int `json:"matchedBranchCount,omitempty"`

	// cleanedBranchCount is the cumulative number of orphan branches deleted by this policy.
	// +optional
	CleanedBranchCount int64 `json:"cleanedBranchCount,omitempty"`

	// lastCleanedBranches lists the most recently deleted (or dry-run matched) orphan branches (capped at 20).
	// +optional
	LastCleanedBranches []CleanedBranchSummary `json:"lastCleanedBranches,omitempty"`

	// observedGeneration is the most recent generation observed by the controller.
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`

	// conditions represent the current state of the BitbucketPRCleanup resource.
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:printcolumn:name="Project",type=string,JSONPath=`.spec.projectKey`
// +kubebuilder:printcolumn:name="Repository",type=string,JSONPath=`.spec.repositorySlug`
// +kubebuilder:printcolumn:name="Pattern",type=string,JSONPath=`.spec.sourceBranchPattern`
// +kubebuilder:printcolumn:name="Schedule",type=string,JSONPath=`.spec.schedule`
// +kubebuilder:printcolumn:name="MaxAge",type=string,JSONPath=`.spec.maxAge`
// +kubebuilder:printcolumn:name="Cleaned",type=integer,JSONPath=`.status.cleanedPRCount`
// +kubebuilder:printcolumn:name="CronJob",type=string,JSONPath=`.status.cronJobName`
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`
// +kubebuilder:resource:shortName=bprc

// BitbucketPRCleanup is the Schema for the bitbucketprcleanups API
type BitbucketPRCleanup struct {
	metav1.TypeMeta `json:",inline"`

	// metadata is a standard object metadata
	// +optional
	metav1.ObjectMeta `json:"metadata,omitzero"`

	// spec defines the desired state of BitbucketPRCleanup
	// +required
	Spec BitbucketPRCleanupSpec `json:"spec"`

	// status defines the observed state of BitbucketPRCleanup
	// +optional
	Status BitbucketPRCleanupStatus `json:"status,omitzero"`
}

// +kubebuilder:object:root=true

// BitbucketPRCleanupList contains a list of BitbucketPRCleanup
type BitbucketPRCleanupList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitzero"`
	Items           []BitbucketPRCleanup `json:"items"`
}

func init() {
	SchemeBuilder.Register(func(s *runtime.Scheme) error {
		s.AddKnownTypes(SchemeGroupVersion, &BitbucketPRCleanup{}, &BitbucketPRCleanupList{})
		return nil
	})
}
