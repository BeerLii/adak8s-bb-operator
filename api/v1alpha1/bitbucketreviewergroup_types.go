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

// DeletionPolicy defines how the Bitbucket reviewer group is handled on CR deletion.
// +kubebuilder:validation:Enum=Delete;Retain
type DeletionPolicy string

const (
	// DeletionPolicyDelete deletes the Bitbucket reviewer group when the CR is deleted.
	DeletionPolicyDelete DeletionPolicy = "Delete"
	// DeletionPolicyRetain keeps the Bitbucket reviewer group when the CR is deleted.
	DeletionPolicyRetain DeletionPolicy = "Retain"
)

// BitbucketReviewerGroupSpec defines the desired state of BitbucketReviewerGroup.
type BitbucketReviewerGroupSpec struct {
	// projectKey is the Bitbucket project key where the reviewer group will be created.
	// +kubebuilder:validation:Required
	// +kubebuilder:validation:MinLength=1
	ProjectKey string `json:"projectKey"`

	// repositorySlug is the Bitbucket repository slug. If empty, the reviewer group
	// will be created at the project level.
	// +optional
	RepositorySlug string `json:"repositorySlug,omitempty"`

	// name is the display name of the reviewer group in Bitbucket.
	// +kubebuilder:validation:Required
	// +kubebuilder:validation:MinLength=1
	Name string `json:"name"`

	// users is the list of Bitbucket usernames that should be members of this reviewer group.
	// +optional
	Users []string `json:"users,omitempty"`

	// deletionPolicy defines what happens to the Bitbucket reviewer group when this CR is deleted.
	// Defaults to "Delete" if the group was created by the operator, or "Retain" if an existing group was adopted.
	// +optional
	DeletionPolicy DeletionPolicy `json:"deletionPolicy,omitempty"`
}

// BitbucketReviewerGroupStatus defines the observed state of BitbucketReviewerGroup.
type BitbucketReviewerGroupStatus struct {
	// reviewerGroupID is the ID of the reviewer group in Bitbucket Data Center.
	// +optional
	ReviewerGroupID *int64 `json:"reviewerGroupID,omitempty"`

	// adopted indicates whether the reviewer group already existed in Bitbucket and was adopted
	// instead of being created by the operator.
	// +optional
	Adopted bool `json:"adopted,omitempty"`

	// syncedUsers is the list of usernames currently synced to the Bitbucket reviewer group.
	// +optional
	SyncedUsers []string `json:"syncedUsers,omitempty"`

	// skippedUsers lists users that were not added because they do not exist or lack
	// permissions on the target Bitbucket project.
	// +optional
	SkippedUsers []SkippedUser `json:"skippedUsers,omitempty"`

	// observedGeneration is the most recent generation observed by the controller.
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`

	// lastSyncedTime is the last time the resource was successfully synced with Bitbucket.
	// +optional
	LastSyncedTime *metav1.Time `json:"lastSyncedTime,omitempty"`

	// conditions represent the current state of the BitbucketReviewerGroup resource.
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:printcolumn:name="Project",type=string,JSONPath=`.spec.projectKey`
// +kubebuilder:printcolumn:name="Repository",type=string,JSONPath=`.spec.repositorySlug`
// +kubebuilder:printcolumn:name="Group Name",type=string,JSONPath=`.spec.name`
// +kubebuilder:printcolumn:name="Group ID",type=integer,JSONPath=`.status.reviewerGroupID`
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`
// +kubebuilder:resource:shortName=brg

// BitbucketReviewerGroup is the Schema for the bitbucketreviewergroups API.
// It manages a reviewer group in Bitbucket Data Center, ensuring the group
// and its members are synchronized with the desired state.
type BitbucketReviewerGroup struct {
	metav1.TypeMeta `json:",inline"`

	// metadata is a standard object metadata
	// +optional
	metav1.ObjectMeta `json:"metadata,omitzero"`

	// spec defines the desired state of BitbucketReviewerGroup
	// +required
	Spec BitbucketReviewerGroupSpec `json:"spec"`

	// status defines the observed state of BitbucketReviewerGroup
	// +optional
	Status BitbucketReviewerGroupStatus `json:"status,omitzero"`
}

// +kubebuilder:object:root=true

// BitbucketReviewerGroupList contains a list of BitbucketReviewerGroup
type BitbucketReviewerGroupList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitzero"`
	Items           []BitbucketReviewerGroup `json:"items"`
}

func init() {
	SchemeBuilder.Register(func(s *runtime.Scheme) error {
		s.AddKnownTypes(SchemeGroupVersion, &BitbucketReviewerGroup{}, &BitbucketReviewerGroupList{})
		return nil
	})
}
