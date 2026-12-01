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
	"strings"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	bitbucketv1alpha1 "github.com/ada/adak8s-bb-operator/api/v1alpha1"
	"github.com/ada/adak8s-bb-operator/internal/bitbucket"
)

const skippedUsersRequeueAfter = 1 * time.Minute

type validatedUsersResult struct {
	ValidUsers     []bitbucket.User
	ValidUsernames []string
	SkippedUsers   []bitbucketv1alpha1.SkippedUser
}

// validateUsersProjectPermission checks each username against Bitbucket to ensure
// the user exists and has permission on the target project (or repository).
// Unauthorized or missing users are returned in SkippedUsers rather than failing the whole list.
func validateUsersProjectPermission(
	ctx context.Context,
	bbClient *bitbucket.Client,
	projectKey, repoSlug string,
	usernames []string,
) (*validatedUsersResult, error) {
	result := &validatedUsersResult{
		ValidUsers:     make([]bitbucket.User, 0, len(usernames)),
		ValidUsernames: make([]string, 0, len(usernames)),
	}

	seen := make(map[string]struct{}, len(usernames))
	for _, username := range usernames {
		if username == "" {
			continue
		}
		if _, dup := seen[username]; dup {
			continue
		}
		seen[username] = struct{}{}

		perm, err := bbClient.CheckUserProjectPermission(ctx, projectKey, repoSlug, username)
		if err != nil {
			return nil, fmt.Errorf("failed to check project permission for user %q: %w", username, err)
		}
		if !perm.HasPermission {
			result.SkippedUsers = append(result.SkippedUsers, bitbucketv1alpha1.SkippedUser{
				Username: username,
				Reason:   perm.Reason,
			})
			continue
		}
		if perm.User != nil {
			result.ValidUsers = append(result.ValidUsers, *perm.User)
		} else {
			result.ValidUsers = append(result.ValidUsers, bitbucket.User{Name: username})
		}
		result.ValidUsernames = append(result.ValidUsernames, username)
	}

	return result, nil
}

func usersValidatedCondition(generation int64, skipped []bitbucketv1alpha1.SkippedUser) metav1.Condition {
	if len(skipped) == 0 {
		return metav1.Condition{
			Type:               bitbucketv1alpha1.ConditionTypeUsersValidated,
			Status:             metav1.ConditionTrue,
			ObservedGeneration: generation,
			Reason:             bitbucketv1alpha1.ReasonUsersValid,
			Message:            "All specified users have Bitbucket project permissions",
		}
	}

	names := make([]string, 0, len(skipped))
	for _, s := range skipped {
		names = append(names, fmt.Sprintf("%s (%s)", s.Username, s.Reason))
	}
	return metav1.Condition{
		Type:               bitbucketv1alpha1.ConditionTypeUsersValidated,
		Status:             metav1.ConditionFalse,
		ObservedGeneration: generation,
		Reason:             bitbucketv1alpha1.ReasonMissingProjectPermission,
		Message:            fmt.Sprintf("Skipped users without Bitbucket project permission: %s", strings.Join(names, "; ")),
	}
}
