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
	"regexp"
	"strconv"
	"strings"
	"time"

	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	bitbucketv1alpha1 "github.com/ada/adak8s-bb-operator/api/v1alpha1"
	"github.com/ada/adak8s-bb-operator/internal/bitbucket"
)

const maxCleanedPRHistory = 20

// RunPRCleanupOnce executes a single PR cleanup scan for the specified BitbucketPRCleanup CR
// and writes the scan results back to the CR's status.
func RunPRCleanupOnce(
	ctx context.Context,
	k8sClient client.Client,
	bbClient *bitbucket.Client,
	key types.NamespacedName,
) error {
	log := logf.FromContext(ctx)

	policy := &bitbucketv1alpha1.BitbucketPRCleanup{}
	if err := k8sClient.Get(ctx, key, policy); err != nil {
		return fmt.Errorf("failed to get BitbucketPRCleanup %s: %w", key.String(), err)
	}

	if policy.Spec.Suspend {
		log.Info("BitbucketPRCleanup policy is suspended, skipping run", "name", policy.Name)
		return nil
	}

	maxAge, err := parseCleanupDuration(policy.Spec.MaxAge)
	if err != nil {
		setPRCleanupCondition(policy, bitbucketv1alpha1.ConditionTypeSynced, metav1.ConditionFalse,
			bitbucketv1alpha1.ReasonSyncFailed, fmt.Sprintf("Invalid maxAge %q: %v", policy.Spec.MaxAge, err))
		_ = k8sClient.Status().Update(ctx, policy)
		return fmt.Errorf("invalid maxAge %q: %w", policy.Spec.MaxAge, err)
	}

	branchMaxAge := maxAge
	if policy.Spec.BranchMaxAge != "" {
		branchMaxAge, err = parseCleanupDuration(policy.Spec.BranchMaxAge)
		if err != nil {
			setPRCleanupCondition(policy, bitbucketv1alpha1.ConditionTypeSynced, metav1.ConditionFalse,
				bitbucketv1alpha1.ReasonSyncFailed, fmt.Sprintf("Invalid branchMaxAge %q: %v", policy.Spec.BranchMaxAge, err))
			_ = k8sClient.Status().Update(ctx, policy)
			return fmt.Errorf("invalid branchMaxAge %q: %w", policy.Spec.BranchMaxAge, err)
		}
	}

	var compiledRegex *regexp.Regexp
	switch policy.Spec.MatchType {
	case bitbucketv1alpha1.BranchMatchRegex:
		compiledRegex, err = regexp.Compile(policy.Spec.SourceBranchPattern)
		if err != nil {
			setPRCleanupCondition(policy, bitbucketv1alpha1.ConditionTypeSynced, metav1.ConditionFalse,
				bitbucketv1alpha1.ReasonSyncFailed, fmt.Sprintf("Invalid regex %q: %v", policy.Spec.SourceBranchPattern, err))
			_ = k8sClient.Status().Update(ctx, policy)
			return fmt.Errorf("invalid regex %q: %w", policy.Spec.SourceBranchPattern, err)
		}
	case bitbucketv1alpha1.BranchMatchGlob:
		compiledRegex, err = compileGlobPattern(policy.Spec.SourceBranchPattern)
		if err != nil {
			setPRCleanupCondition(policy, bitbucketv1alpha1.ConditionTypeSynced, metav1.ConditionFalse,
				bitbucketv1alpha1.ReasonSyncFailed, fmt.Sprintf("Invalid glob %q: %v", policy.Spec.SourceBranchPattern, err))
			_ = k8sClient.Status().Update(ctx, policy)
			return fmt.Errorf("invalid glob %q: %w", policy.Spec.SourceBranchPattern, err)
		}
	}

	prs, err := bbClient.ListPullRequests(ctx, policy.Spec.ProjectKey, policy.Spec.RepositorySlug, "OPEN")
	if err != nil {
		setPRCleanupCondition(policy, bitbucketv1alpha1.ConditionTypeSynced, metav1.ConditionFalse,
			bitbucketv1alpha1.ReasonSyncFailed, fmt.Sprintf("Failed to list pull requests: %v", err))
		_ = k8sClient.Status().Update(ctx, policy)
		return fmt.Errorf("failed to list open pull requests: %w", err)
	}

	now := time.Now()
	matchedCount := 0
	var newSummaries []bitbucketv1alpha1.CleanedPRSummary
	var firstErr error
	activePRBranches := make(map[string]struct{})
	markBranchActive := func(ref bitbucket.PullRequestRef) {
		if ref.Repository.Project.Key == policy.Spec.ProjectKey && ref.Repository.Slug == policy.Spec.RepositorySlug {
			if ref.ID != "" {
				activePRBranches[ref.ID] = struct{}{}
			}
			if ref.DisplayID != "" {
				activePRBranches[ref.DisplayID] = struct{}{}
			}
		}
	}

	log.Info("Scanning open pull requests",
		"projectKey", policy.Spec.ProjectKey,
		"repositorySlug", policy.Spec.RepositorySlug,
		"openPRs", len(prs),
		"pattern", policy.Spec.SourceBranchPattern,
		"matchType", policy.Spec.MatchType,
		"maxAge", policy.Spec.MaxAge,
		"dryRun", policy.Spec.DryRun,
	)

	for _, pr := range prs {
		markBranchActive(pr.ToRef)

		branchName := pr.FromRef.DisplayID
		if branchName == "" {
			branchName = pr.FromRef.ID
		}
		if !matchesSourceBranch(branchName, policy.Spec.SourceBranchPattern, policy.Spec.MatchType, compiledRegex) {
			markBranchActive(pr.FromRef)
			continue
		}

		refMillis := pr.UpdatedDate
		if policy.Spec.AgeBasis == bitbucketv1alpha1.PRAgeBasisCreatedDate || refMillis == 0 {
			refMillis = pr.CreatedDate
		}
		if refMillis <= 0 || now.Sub(time.UnixMilli(refMillis)) < maxAge {
			markBranchActive(pr.FromRef)
			continue
		}

		matchedCount++
		if policy.Spec.DryRun {
			markBranchActive(pr.FromRef)
			log.Info("DryRun: matched stale tenant PR",
				"prID", pr.ID, "sourceBranch", branchName, "title", pr.Title)
			newSummaries = append(newSummaries, bitbucketv1alpha1.CleanedPRSummary{
				ID:           pr.ID,
				Title:        pr.Title,
				SourceBranch: branchName,
				Action:       "DryRunMatched",
				CleanedAt:    metav1.NewTime(now),
			})
			continue
		}

		if policy.Spec.Comment != "" {
			if err := bbClient.AddPullRequestComment(ctx,
				policy.Spec.ProjectKey, policy.Spec.RepositorySlug, pr.ID, policy.Spec.Comment); err != nil {
				log.Error(err, "Failed to add cleanup comment to PR", "prID", pr.ID)
				markBranchActive(pr.FromRef)
				if firstErr == nil {
					firstErr = err
				}
				continue
			}
		}

		if err := bbClient.DeclinePullRequest(ctx,
			policy.Spec.ProjectKey, policy.Spec.RepositorySlug, pr.ID, pr.Version); err != nil {
			log.Error(err, "Failed to decline PR", "prID", pr.ID)
			markBranchActive(pr.FromRef)
			if firstErr == nil {
				firstErr = err
			}
			continue
		}

		actionLabel := "Declined"
		if policy.Spec.Action == bitbucketv1alpha1.PRCleanupActionDeclineAndDeleteBranch &&
			pr.FromRef.Repository.Project.Key == policy.Spec.ProjectKey &&
			pr.FromRef.Repository.Slug == policy.Spec.RepositorySlug &&
			pr.FromRef.ID != "" {
			if err := bbClient.DeleteBranch(ctx,
				policy.Spec.ProjectKey, policy.Spec.RepositorySlug, pr.FromRef.ID); err != nil {
				log.Error(err, "Declined PR but failed to delete source branch", "prID", pr.ID, "branch", pr.FromRef.ID)
				if firstErr == nil {
					firstErr = err
				}
			} else {
				actionLabel = "DeclinedAndBranchDeleted"
			}
		}

		log.Info("Cleaned stale tenant PR",
			"prID", pr.ID, "sourceBranch", branchName, "title", pr.Title, "action", actionLabel)
		policy.Status.CleanedPRCount++
		newSummaries = append(newSummaries, bitbucketv1alpha1.CleanedPRSummary{
			ID:           pr.ID,
			Title:        pr.Title,
			SourceBranch: branchName,
			Action:       actionLabel,
			CleanedAt:    metav1.NewTime(now),
		})
	}

	scanTime := metav1.NewTime(now)
	policy.Status.LastScanTime = &scanTime
	policy.Status.ScannedPRCount = len(prs)
	policy.Status.MatchedPRCount = matchedCount
	policy.Status.ObservedGeneration = policy.Generation

	if len(newSummaries) > 0 {
		combined := append(newSummaries, policy.Status.LastCleanedPRs...)
		if len(combined) > maxCleanedPRHistory {
			combined = combined[:maxCleanedPRHistory]
		}
		policy.Status.LastCleanedPRs = combined
	}

	// Clean up orphan branches (matching sourceBranchPattern, no active OPEN PR, older than branchMaxAge)
	if policy.Spec.CleanupOrphanBranches {
		branches, err := bbClient.ListBranches(ctx, policy.Spec.ProjectKey, policy.Spec.RepositorySlug)
		if err != nil {
			log.Error(err, "Failed to list branches for orphan branch cleanup")
			if firstErr == nil {
				firstErr = err
			}
		} else {
			matchedBranches := 0
			var newBranchSummaries []bitbucketv1alpha1.CleanedBranchSummary

			for _, branch := range branches {
				if branch.IsDefault {
					continue
				}
				bName := branch.DisplayID
				if bName == "" {
					bName = branch.ID
				}
				if !matchesSourceBranch(bName, policy.Spec.SourceBranchPattern, policy.Spec.MatchType, compiledRegex) {
					continue
				}
				if _, active := activePRBranches[branch.ID]; active {
					continue
				}
				if _, active := activePRBranches[branch.DisplayID]; active {
					continue
				}

				if branch.LatestCommit == "" {
					continue
				}
				commit, err := bbClient.GetCommit(ctx, policy.Spec.ProjectKey, policy.Spec.RepositorySlug, branch.LatestCommit)
				if err != nil {
					log.Error(err, "Failed to get latest commit for branch", "branch", bName, "commit", branch.LatestCommit)
					if firstErr == nil {
						firstErr = err
					}
					continue
				}
				commitTS := commit.CommitterTimestamp
				if commitTS == 0 {
					commitTS = commit.AuthorTimestamp
				}
				if commitTS <= 0 || now.Sub(time.UnixMilli(commitTS)) < branchMaxAge {
					continue
				}

				matchedBranches++
				if policy.Spec.DryRun {
					log.Info("DryRun: matched orphan branch",
						"branch", bName, "latestCommit", branch.LatestCommit)
					newBranchSummaries = append(newBranchSummaries, bitbucketv1alpha1.CleanedBranchSummary{
						Name:         bName,
						LatestCommit: branch.LatestCommit,
						Action:       "DryRunMatched",
						CleanedAt:    metav1.NewTime(now),
					})
					continue
				}

				if err := bbClient.DeleteBranch(ctx, policy.Spec.ProjectKey, policy.Spec.RepositorySlug, branch.ID); err != nil {
					log.Error(err, "Failed to delete orphan branch", "branch", bName)
					if firstErr == nil {
						firstErr = err
					}
					continue
				}

				log.Info("Deleted orphan tenant branch",
					"branch", bName, "latestCommit", branch.LatestCommit)
				policy.Status.CleanedBranchCount++
				newBranchSummaries = append(newBranchSummaries, bitbucketv1alpha1.CleanedBranchSummary{
					Name:         bName,
					LatestCommit: branch.LatestCommit,
					Action:       "Deleted",
					CleanedAt:    metav1.NewTime(now),
				})
			}

			policy.Status.ScannedBranchCount = len(branches)
			policy.Status.MatchedBranchCount = matchedBranches
			if len(newBranchSummaries) > 0 {
				combinedBranches := append(newBranchSummaries, policy.Status.LastCleanedBranches...)
				if len(combinedBranches) > maxCleanedPRHistory {
					combinedBranches = combinedBranches[:maxCleanedPRHistory]
				}
				policy.Status.LastCleanedBranches = combinedBranches
			}
		}
	}

	if firstErr != nil {
		setPRCleanupCondition(policy, bitbucketv1alpha1.ConditionTypeSynced, metav1.ConditionFalse,
			bitbucketv1alpha1.ReasonSyncFailed, fmt.Sprintf("Completed scan with errors: %v", firstErr))
	} else {
		setPRCleanupCondition(policy, bitbucketv1alpha1.ConditionTypeSynced, metav1.ConditionTrue,
			bitbucketv1alpha1.ReasonSyncSuccess, fmt.Sprintf("Scanned %d open PRs, matched %d", len(prs), matchedCount))
	}

	if err := k8sClient.Status().Update(ctx, policy); err != nil {
		return fmt.Errorf("failed to update BitbucketPRCleanup status: %w", err)
	}

	return firstErr
}

func setPRCleanupCondition(policy *bitbucketv1alpha1.BitbucketPRCleanup, condType string, status metav1.ConditionStatus, reason, message string) {
	meta.SetStatusCondition(&policy.Status.Conditions, metav1.Condition{
		Type:               condType,
		Status:             status,
		ObservedGeneration: policy.Generation,
		Reason:             reason,
		Message:            message,
	})
}

// parseCleanupDuration parses durations supporting day suffix (e.g. "7d") or Go duration strings (e.g. "168h", "30m").
func parseCleanupDuration(raw string) (time.Duration, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, fmt.Errorf("duration cannot be empty")
	}
	var d time.Duration
	if strings.HasSuffix(s, "d") {
		daysStr := strings.TrimSuffix(s, "d")
		days, err := strconv.ParseFloat(daysStr, 64)
		if err != nil {
			return 0, fmt.Errorf("invalid day duration %q: %w", raw, err)
		}
		d = time.Duration(days * float64(24*time.Hour))
	} else {
		var err error
		d, err = time.ParseDuration(s)
		if err != nil {
			return 0, err
		}
	}
	if d <= 0 {
		return 0, fmt.Errorf("duration must be positive, got %q", raw)
	}
	return d, nil
}

func matchesSourceBranch(branch, pattern string, matchType bitbucketv1alpha1.BranchMatchType, compiledRegex *regexp.Regexp) bool {
	switch matchType {
	case bitbucketv1alpha1.BranchMatchPrefix:
		return strings.HasPrefix(branch, pattern)
	case bitbucketv1alpha1.BranchMatchGlob, bitbucketv1alpha1.BranchMatchRegex:
		if compiledRegex == nil {
			return false
		}
		return compiledRegex.MatchString(branch)
	default: // BranchMatchContains
		return strings.Contains(branch, pattern)
	}
}

// compileGlobPattern converts a branch glob pattern (supporting *, **, ?) into an anchored regexp.
func compileGlobPattern(pattern string) (*regexp.Regexp, error) {
	var b strings.Builder
	b.WriteString("^")
	for i := 0; i < len(pattern); i++ {
		switch pattern[i] {
		case '*':
			if i+1 < len(pattern) && pattern[i+1] == '*' {
				b.WriteString(".*")
				i++
			} else {
				b.WriteString("[^/]*")
			}
		case '?':
			b.WriteString("[^/]")
		default:
			b.WriteString(regexp.QuoteMeta(string(pattern[i])))
		}
	}
	b.WriteString("$")
	return regexp.Compile(b.String())
}
