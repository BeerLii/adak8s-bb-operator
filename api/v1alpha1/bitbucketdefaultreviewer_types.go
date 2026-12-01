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

// BranchMatcher defines a branch matcher for default reviewer conditions.
type BranchMatcher struct {
	// id is the branch matcher identifier. Use "any" for ANY_REF type,
	// or a ref pattern like "refs/heads/main" for BRANCH type,
	// or a pattern like "release/**" for PATTERN type.
	// +kubebuilder:validation:Required
	ID string `json:"id"`

	// type is the matcher type.
	// +kubebuilder:validation:Required
	// +kubebuilder:validation:Enum=ANY_REF;BRANCH;PATTERN;MODEL_CATEGORY;MODEL_BRANCH
	Type BranchMatcherType `json:"type"`
}

// BranchMatcherType is the type of branch matcher.
// +kubebuilder:validation:Enum=ANY_REF;BRANCH;PATTERN;MODEL_CATEGORY;MODEL_BRANCH
type BranchMatcherType string

const (
	// BranchMatcherAnyRef matches any branch.
	BranchMatcherAnyRef BranchMatcherType = "ANY_REF"
	// BranchMatcherBranch matches a specific branch.
	BranchMatcherBranch BranchMatcherType = "BRANCH"
	// BranchMatcherPattern matches a glob pattern.
	BranchMatcherPattern BranchMatcherType = "PATTERN"
	// BranchMatcherModelCategory matches a model category.
	BranchMatcherModelCategory BranchMatcherType = "MODEL_CATEGORY"
	// BranchMatcherModelBranch matches a model branch.
	BranchMatcherModelBranch BranchMatcherType = "MODEL_BRANCH"
)

// ReviewerGroupRef references a BitbucketReviewerGroup CR in the same namespace.
type ReviewerGroupRef struct {
	// name is the name of the BitbucketReviewerGroup CR in the same namespace.
	// +kubebuilder:validation:Required
	Name string `json:"name"`
}

// BitbucketDefaultReviewerSpec defines the desired state of BitbucketDefaultReviewer.
type BitbucketDefaultReviewerSpec struct {
	// projectKey is the Bitbucket project key.
	// +kubebuilder:validation:Required
	// +kubebuilder:validation:MinLength=1
	ProjectKey string `json:"projectKey"`

	// repositorySlug is the Bitbucket repository slug.
	// +kubebuilder:validation:Required
	// +kubebuilder:validation:MinLength=1
	RepositorySlug string `json:"repositorySlug"`

	// sourceMatcher defines which source branches trigger this default reviewer rule.
	// +kubebuilder:validation:Required
	SourceMatcher BranchMatcher `json:"sourceMatcher"`

	// targetMatcher defines which target branches trigger this default reviewer rule.
	// +kubebuilder:validation:Required
	TargetMatcher BranchMatcher `json:"targetMatcher"`

	// reviewers is a list of Bitbucket usernames to add as individual default reviewers.
	// +optional
	Reviewers []string `json:"reviewers,omitempty"`

	// reviewerGroups is a list of references to BitbucketReviewerGroup CRs.
	// The reviewer group IDs from these CRs will be used in the default reviewer rule.
	// +optional
	ReviewerGroups []ReviewerGroupRef `json:"reviewerGroups,omitempty"`

	// requiredApprovals is the number of required approvals for pull requests
	// matching this condition. Defaults to 0 (all reviewers are optional).
	// +kubebuilder:validation:Minimum=0
	// +kubebuilder:default=0
	// +optional
	RequiredApprovals int `json:"requiredApprovals,omitempty"`
}

// BitbucketDefaultReviewerStatus defines the observed state of BitbucketDefaultReviewer.
type BitbucketDefaultReviewerStatus struct {
	// conditionID is the ID of the default reviewer condition in Bitbucket Data Center.
	// +optional
	ConditionID *int64 `json:"conditionID,omitempty"`

	// observedGeneration is the most recent generation observed by the controller.
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`

	// lastSyncedTime is the last time the resource was successfully synced with Bitbucket.
	// +optional
	LastSyncedTime *metav1.Time `json:"lastSyncedTime,omitempty"`

	// resolvedReviewerGroupIDs is the list of reviewer group IDs resolved from the reviewerGroups refs.
	// +optional
	ResolvedReviewerGroupIDs []int64 `json:"resolvedReviewerGroupIDs,omitempty"`

	// syncedReviewers is the list of individual usernames currently synced to the default reviewer rule.
	// +optional
	SyncedReviewers []string `json:"syncedReviewers,omitempty"`

	// skippedReviewers lists individual reviewers that were not added because they do not exist
	// or lack permissions on the target Bitbucket project.
	// +optional
	SkippedReviewers []SkippedUser `json:"skippedReviewers,omitempty"`

	// conditions represent the current state of the BitbucketDefaultReviewer resource.
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:printcolumn:name="Project",type=string,JSONPath=`.spec.projectKey`
// +kubebuilder:printcolumn:name="Repository",type=string,JSONPath=`.spec.repositorySlug`
// +kubebuilder:printcolumn:name="Source",type=string,JSONPath=`.spec.sourceMatcher.id`
// +kubebuilder:printcolumn:name="Target",type=string,JSONPath=`.spec.targetMatcher.id`
// +kubebuilder:printcolumn:name="Condition ID",type=integer,JSONPath=`.status.conditionID`
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`
// +kubebuilder:resource:shortName=bdr

// BitbucketDefaultReviewer is the Schema for the bitbucketdefaultreviewers API.
// It manages a default reviewer condition/rule in Bitbucket Data Center.
type BitbucketDefaultReviewer struct {
	metav1.TypeMeta `json:",inline"`

	// metadata is a standard object metadata
	// +optional
	metav1.ObjectMeta `json:"metadata,omitzero"`

	// spec defines the desired state of BitbucketDefaultReviewer
	// +required
	Spec BitbucketDefaultReviewerSpec `json:"spec"`

	// status defines the observed state of BitbucketDefaultReviewer
	// +optional
	Status BitbucketDefaultReviewerStatus `json:"status,omitzero"`
}

// +kubebuilder:object:root=true

// BitbucketDefaultReviewerList contains a list of BitbucketDefaultReviewer
type BitbucketDefaultReviewerList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitzero"`
	Items           []BitbucketDefaultReviewer `json:"items"`
}

func init() {
	SchemeBuilder.Register(func(s *runtime.Scheme) error {
		s.AddKnownTypes(SchemeGroupVersion, &BitbucketDefaultReviewer{}, &BitbucketDefaultReviewerList{})
		return nil
	})
}
