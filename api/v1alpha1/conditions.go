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

const (
	// ConditionTypeSynced indicates whether the resource is synced with Bitbucket.
	ConditionTypeSynced = "Synced"

	// ConditionTypeReady indicates whether the resource is ready.
	ConditionTypeReady = "Ready"

	// ConditionTypeReviewerGroupResolved indicates whether the referenced
	// reviewer groups have been successfully resolved.
	ConditionTypeReviewerGroupResolved = "ReviewerGroupResolved"

	// ConditionTypeUsersValidated indicates whether all specified users exist
	// and have the required Bitbucket project permissions.
	ConditionTypeUsersValidated = "UsersValidated"

	// ReasonSyncSuccess indicates a successful sync.
	ReasonSyncSuccess = "SyncSuccess"

	// ReasonSyncFailed indicates a failed sync.
	ReasonSyncFailed = "SyncFailed"

	// ReasonCreating indicates the resource is being created.
	ReasonCreating = "Creating"

	// ReasonDeleting indicates the resource is being deleted.
	ReasonDeleting = "Deleting"

	// ReasonReviewerGroupNotFound indicates a referenced reviewer group was not found.
	ReasonReviewerGroupNotFound = "ReviewerGroupNotFound"

	// ReasonReviewerGroupNotReady indicates a referenced reviewer group is not ready.
	ReasonReviewerGroupNotReady = "ReviewerGroupNotReady"

	// ReasonResolved indicates all reviewer groups are resolved.
	ReasonResolved = "Resolved"

	// ReasonUsersValid indicates all specified users have required project permissions.
	ReasonUsersValid = "UsersValid"

	// ReasonMissingProjectPermission indicates one or more users lack Bitbucket project permissions.
	ReasonMissingProjectPermission = "MissingProjectPermission"
)

// SkippedUser records a user that was skipped during sync due to missing
// Bitbucket project permissions or user lookup failure.
type SkippedUser struct {
	// username is the Bitbucket username.
	Username string `json:"username"`

	// reason explains why the user was skipped.
	Reason string `json:"reason"`
}

const (
	// FinalizerName is the finalizer name used by this operator.
	FinalizerName = "bitbucket.ada.com/finalizer"
)
