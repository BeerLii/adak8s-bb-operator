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

package bitbucket

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// ErrUserNotFound is returned when a Bitbucket user does not exist.
var ErrUserNotFound = errors.New("user not found")

// ClientConfig holds configuration options for the Bitbucket Data Center REST API client.
type ClientConfig struct {
	BaseURL            string
	Token              string
	Username           string
	Password           string
	InsecureSkipVerify bool
	Timeout            time.Duration
}

// Client is an HTTP client for the Bitbucket Data Center REST API.
type Client struct {
	baseURL    string
	httpClient *http.Client
	token      string
	username   string
	password   string
}

// NewClient creates a new Bitbucket Data Center REST API client using basic authentication.
func NewClient(baseURL, username, password string) *Client {
	return NewClientWithConfig(ClientConfig{
		BaseURL:  baseURL,
		Username: username,
		Password: password,
	})
}

// NewClientWithConfig creates a new Bitbucket Data Center REST API client from ClientConfig.
func NewClientWithConfig(cfg ClientConfig) *Client {
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = 30 * time.Second
	}

	transport := http.DefaultTransport.(*http.Transport).Clone()
	if cfg.InsecureSkipVerify {
		transport.TLSClientConfig = &tls.Config{InsecureSkipVerify: true} //nolint:gosec // user-configured for private networks
	}

	return &Client{
		baseURL: strings.TrimRight(cfg.BaseURL, "/"),
		httpClient: &http.Client{
			Timeout:   timeout,
			Transport: transport,
		},
		token:    cfg.Token,
		username: cfg.Username,
		password: cfg.Password,
	}
}

// doRequest performs an authenticated HTTP request.
func (c *Client) doRequest(ctx context.Context, method, path string, body interface{}) ([]byte, int, error) {
	var reqBody io.Reader
	if body != nil {
		jsonBytes, err := json.Marshal(body)
		if err != nil {
			return nil, 0, fmt.Errorf("failed to marshal request body: %w", err)
		}
		reqBody = bytes.NewReader(jsonBytes)
	}

	url := fmt.Sprintf("%s%s", c.baseURL, path)
	req, err := http.NewRequestWithContext(ctx, method, url, reqBody)
	if err != nil {
		return nil, 0, fmt.Errorf("failed to create request: %w", err)
	}

	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	} else if c.username != "" || c.password != "" {
		req.SetBasicAuth(c.username, c.password)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Accept", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, 0, fmt.Errorf("request failed: %w", err)
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, resp.StatusCode, fmt.Errorf("failed to read response body: %w", err)
	}

	return respBody, resp.StatusCode, nil
}

// --- Reviewer Group Types ---

// ReviewerGroup represents a reviewer group in Bitbucket Data Center.
type ReviewerGroup struct {
	ID    int64          `json:"id,omitempty"`
	Name  string         `json:"name"`
	Users []ReviewerUser `json:"users"`
}

// ReviewerUser represents a user reference in a reviewer group.
type ReviewerUser struct {
	ID   int64  `json:"id,omitempty"`
	Name string `json:"name,omitempty"`
}

// PagedResponse represents a paginated response from Bitbucket.
type PagedResponse struct {
	Size          int             `json:"size"`
	Limit         int             `json:"limit"`
	Start         int             `json:"start"`
	IsLastPage    bool            `json:"isLastPage"`
	NextPageStart int             `json:"nextPageStart"`
	Values        json.RawMessage `json:"values"`
}

// --- Reviewer Group Operations ---

// reviewerGroupBasePath returns the base path for reviewer group API calls.
func (c *Client) reviewerGroupBasePath(projectKey, repoSlug string) string {
	if repoSlug != "" {
		return fmt.Sprintf("/rest/api/1.0/projects/%s/repos/%s/settings/reviewer-groups", projectKey, repoSlug)
	}
	return fmt.Sprintf("/rest/api/1.0/projects/%s/settings/reviewer-groups", projectKey)
}

// CreateReviewerGroup creates a new reviewer group.
func (c *Client) CreateReviewerGroup(ctx context.Context, projectKey, repoSlug string, group *ReviewerGroup) (*ReviewerGroup, error) {
	path := c.reviewerGroupBasePath(projectKey, repoSlug)

	respBody, statusCode, err := c.doRequest(ctx, http.MethodPost, path, group)
	if err != nil {
		return nil, err
	}

	if statusCode != http.StatusOK && statusCode != http.StatusCreated {
		return nil, fmt.Errorf("failed to create reviewer group, status: %d, body: %s", statusCode, string(respBody))
	}

	var created ReviewerGroup
	if err := json.Unmarshal(respBody, &created); err != nil {
		return nil, fmt.Errorf("failed to unmarshal response: %w", err)
	}

	return &created, nil
}

// GetReviewerGroup gets a reviewer group by ID.
func (c *Client) GetReviewerGroup(ctx context.Context, projectKey, repoSlug string, groupID int64) (*ReviewerGroup, error) {
	path := fmt.Sprintf("%s/%d", c.reviewerGroupBasePath(projectKey, repoSlug), groupID)

	respBody, statusCode, err := c.doRequest(ctx, http.MethodGet, path, nil)
	if err != nil {
		return nil, err
	}

	if statusCode == http.StatusNotFound {
		return nil, nil // group doesn't exist
	}

	if statusCode != http.StatusOK {
		return nil, fmt.Errorf("failed to get reviewer group, status: %d, body: %s", statusCode, string(respBody))
	}

	var group ReviewerGroup
	if err := json.Unmarshal(respBody, &group); err != nil {
		return nil, fmt.Errorf("failed to unmarshal response: %w", err)
	}

	return &group, nil
}

// UpdateReviewerGroup updates an existing reviewer group.
func (c *Client) UpdateReviewerGroup(ctx context.Context, projectKey, repoSlug string, groupID int64, group *ReviewerGroup) (*ReviewerGroup, error) {
	path := fmt.Sprintf("%s/%d", c.reviewerGroupBasePath(projectKey, repoSlug), groupID)

	respBody, statusCode, err := c.doRequest(ctx, http.MethodPut, path, group)
	if err != nil {
		return nil, err
	}

	if statusCode != http.StatusOK {
		return nil, fmt.Errorf("failed to update reviewer group, status: %d, body: %s", statusCode, string(respBody))
	}

	var updated ReviewerGroup
	if err := json.Unmarshal(respBody, &updated); err != nil {
		return nil, fmt.Errorf("failed to unmarshal response: %w", err)
	}

	return &updated, nil
}

// DeleteReviewerGroup deletes a reviewer group by ID.
func (c *Client) DeleteReviewerGroup(ctx context.Context, projectKey, repoSlug string, groupID int64) error {
	path := fmt.Sprintf("%s/%d", c.reviewerGroupBasePath(projectKey, repoSlug), groupID)

	respBody, statusCode, err := c.doRequest(ctx, http.MethodDelete, path, nil)
	if err != nil {
		return err
	}

	if statusCode != http.StatusNoContent && statusCode != http.StatusOK && statusCode != http.StatusNotFound {
		return fmt.Errorf("failed to delete reviewer group, status: %d, body: %s", statusCode, string(respBody))
	}

	return nil
}

// ListReviewerGroups lists all reviewer groups for a project/repo across all pages.
func (c *Client) ListReviewerGroups(ctx context.Context, projectKey, repoSlug string) ([]ReviewerGroup, error) {
	basePath := c.reviewerGroupBasePath(projectKey, repoSlug)
	var allGroups []ReviewerGroup
	start := 0

	for {
		path := fmt.Sprintf("%s?start=%d&limit=100", basePath, start)
		respBody, statusCode, err := c.doRequest(ctx, http.MethodGet, path, nil)
		if err != nil {
			return nil, err
		}

		if statusCode != http.StatusOK {
			return nil, fmt.Errorf("failed to list reviewer groups, status: %d, body: %s", statusCode, string(respBody))
		}

		var paged PagedResponse
		if err := json.Unmarshal(respBody, &paged); err != nil {
			return nil, fmt.Errorf("failed to unmarshal paged response: %w", err)
		}

		var groups []ReviewerGroup
		if err := json.Unmarshal(paged.Values, &groups); err != nil {
			return nil, fmt.Errorf("failed to unmarshal reviewer groups: %w", err)
		}
		allGroups = append(allGroups, groups...)

		if paged.IsLastPage || len(groups) == 0 {
			break
		}
		if paged.NextPageStart > start {
			start = paged.NextPageStart
		} else {
			start += len(groups)
		}
	}

	return allGroups, nil
}

// FindReviewerGroupByName looks up an existing reviewer group by exact name.
// Returns nil, nil if no matching group exists.
func (c *Client) FindReviewerGroupByName(ctx context.Context, projectKey, repoSlug, name string) (*ReviewerGroup, error) {
	groups, err := c.ListReviewerGroups(ctx, projectKey, repoSlug)
	if err != nil {
		return nil, err
	}
	for i := range groups {
		if groups[i].Name == name {
			return &groups[i], nil
		}
	}
	return nil, nil
}

// --- Default Reviewer Types ---

// DefaultReviewerCondition represents a default reviewer condition/rule in Bitbucket.
type DefaultReviewerCondition struct {
	ID                int64              `json:"id,omitempty"`
	SourceMatcher     RefMatcher         `json:"sourceMatcher"`
	TargetMatcher     RefMatcher         `json:"targetMatcher"`
	Reviewers         []ReviewerRef      `json:"reviewers"`
	ReviewerGroups    []ReviewerGroupRef `json:"reviewerGroups"`
	RequiredApprovals int                `json:"requiredApprovals"`
}

// RefMatcher represents a branch reference matcher.
type RefMatcher struct {
	ID   string        `json:"id"`
	Type RefMatcherType `json:"type"`
}

// RefMatcherType represents the type information of a ref matcher.
type RefMatcherType struct {
	ID string `json:"id"`
}

// ReviewerRef represents a user reference in a default reviewer condition.
type ReviewerRef struct {
	ID   int64  `json:"id,omitempty"`
	Name string `json:"name,omitempty"`
}

// ReviewerGroupRef represents a reviewer group reference in a default reviewer condition.
type ReviewerGroupRef struct {
	ID int64 `json:"id"`
}

// --- Default Reviewer Operations ---

// defaultReviewerBasePath returns the base path for default reviewer API calls.
func (c *Client) defaultReviewerBasePath(projectKey, repoSlug string) string {
	return fmt.Sprintf("/rest/default-reviewers/latest/projects/%s/repos/%s/conditions", projectKey, repoSlug)
}

func (c *Client) defaultReviewerConditionPath(projectKey, repoSlug string) string {
	return fmt.Sprintf("/rest/default-reviewers/latest/projects/%s/repos/%s/condition", projectKey, repoSlug)
}

// GetDefaultReviewerConditions gets all default reviewer conditions for a repository.
func (c *Client) GetDefaultReviewerConditions(ctx context.Context, projectKey, repoSlug string) ([]DefaultReviewerCondition, error) {
	path := c.defaultReviewerBasePath(projectKey, repoSlug)

	respBody, statusCode, err := c.doRequest(ctx, http.MethodGet, path, nil)
	if err != nil {
		return nil, err
	}

	if statusCode != http.StatusOK {
		return nil, fmt.Errorf("failed to get default reviewer conditions, status: %d, body: %s", statusCode, string(respBody))
	}

	var conditions []DefaultReviewerCondition
	if err := json.Unmarshal(respBody, &conditions); err != nil {
		return nil, fmt.Errorf("failed to unmarshal response: %w", err)
	}

	return conditions, nil
}

// CreateDefaultReviewerCondition creates a new default reviewer condition.
func (c *Client) CreateDefaultReviewerCondition(ctx context.Context, projectKey, repoSlug string, condition *DefaultReviewerCondition) (*DefaultReviewerCondition, error) {
	path := c.defaultReviewerConditionPath(projectKey, repoSlug)

	respBody, statusCode, err := c.doRequest(ctx, http.MethodPost, path, condition)
	if err != nil {
		return nil, err
	}

	if statusCode != http.StatusOK && statusCode != http.StatusCreated {
		return nil, fmt.Errorf("failed to create default reviewer condition, status: %d, body: %s", statusCode, string(respBody))
	}

	var created DefaultReviewerCondition
	if err := json.Unmarshal(respBody, &created); err != nil {
		return nil, fmt.Errorf("failed to unmarshal response: %w", err)
	}

	return &created, nil
}

// UpdateDefaultReviewerCondition updates an existing default reviewer condition.
func (c *Client) UpdateDefaultReviewerCondition(ctx context.Context, projectKey, repoSlug string, conditionID int64, condition *DefaultReviewerCondition) (*DefaultReviewerCondition, error) {
	path := fmt.Sprintf("%s/%d", c.defaultReviewerConditionPath(projectKey, repoSlug), conditionID)

	condition.ID = conditionID
	respBody, statusCode, err := c.doRequest(ctx, http.MethodPut, path, condition)
	if err != nil {
		return nil, err
	}

	if statusCode != http.StatusOK {
		return nil, fmt.Errorf("failed to update default reviewer condition, status: %d, body: %s", statusCode, string(respBody))
	}

	var updated DefaultReviewerCondition
	if err := json.Unmarshal(respBody, &updated); err != nil {
		return nil, fmt.Errorf("failed to unmarshal response: %w", err)
	}

	return &updated, nil
}

// DeleteDefaultReviewerCondition deletes a default reviewer condition.
func (c *Client) DeleteDefaultReviewerCondition(ctx context.Context, projectKey, repoSlug string, conditionID int64) error {
	path := fmt.Sprintf("%s/%d", c.defaultReviewerConditionPath(projectKey, repoSlug), conditionID)

	respBody, statusCode, err := c.doRequest(ctx, http.MethodDelete, path, nil)
	if err != nil {
		return err
	}

	if statusCode != http.StatusNoContent && statusCode != http.StatusOK && statusCode != http.StatusNotFound {
		return fmt.Errorf("failed to delete default reviewer condition, status: %d, body: %s", statusCode, string(respBody))
	}

	return nil
}

// --- User Lookup ---

// User represents a Bitbucket user.
type User struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	DisplayName string `json:"displayName"`
	Slug        string `json:"slug"`
}

// GetUser looks up a Bitbucket user by username.
func (c *Client) GetUser(ctx context.Context, username string) (*User, error) {
	path := fmt.Sprintf("/rest/api/1.0/users/%s", username)

	respBody, statusCode, err := c.doRequest(ctx, http.MethodGet, path, nil)
	if err != nil {
		return nil, err
	}

	if statusCode == http.StatusNotFound {
		return nil, fmt.Errorf("%w: %q", ErrUserNotFound, username)
	}

	if statusCode != http.StatusOK {
		return nil, fmt.Errorf("failed to get user %q, status: %d, body: %s", username, statusCode, string(respBody))
	}

	var user User
	if err := json.Unmarshal(respBody, &user); err != nil {
		return nil, fmt.Errorf("failed to unmarshal user response: %w", err)
	}

	return &user, nil
}

// --- Project & Permission Lookup ---

// Project represents a Bitbucket Data Center project.
type Project struct {
	Key    string `json:"key"`
	Name   string `json:"name"`
	Public bool   `json:"public"`
}

// UserPermission represents a user permission entry on a Bitbucket project or repository.
type UserPermission struct {
	User       User   `json:"user"`
	Permission string `json:"permission"`
}

// GroupPermission represents a group permission entry on a Bitbucket project or repository.
type GroupPermission struct {
	Group struct {
		Name string `json:"name"`
	} `json:"group"`
	Permission string `json:"permission"`
}

// UserPermissionResult describes whether a user exists and has permission on a Bitbucket project.
type UserPermissionResult struct {
	Username      string
	User          *User
	HasPermission bool
	Reason        string
}

// GetProject retrieves a Bitbucket project by key.
func (c *Client) GetProject(ctx context.Context, projectKey string) (*Project, error) {
	path := fmt.Sprintf("/rest/api/1.0/projects/%s", url.PathEscape(projectKey))

	respBody, statusCode, err := c.doRequest(ctx, http.MethodGet, path, nil)
	if err != nil {
		return nil, err
	}

	if statusCode == http.StatusNotFound {
		return nil, fmt.Errorf("project %q not found", projectKey)
	}

	if statusCode != http.StatusOK {
		return nil, fmt.Errorf("failed to get project %q, status: %d, body: %s", projectKey, statusCode, string(respBody))
	}

	var proj Project
	if err := json.Unmarshal(respBody, &proj); err != nil {
		return nil, fmt.Errorf("failed to unmarshal project response: %w", err)
	}

	return &proj, nil
}

// hasDirectUserPermission checks if a user has explicit user-level permission at the given permissions/users endpoint.
func (c *Client) hasDirectUserPermission(ctx context.Context, basePath, username string) (bool, error) {
	path := fmt.Sprintf("%s?filter=%s&limit=100", basePath, url.QueryEscape(username))
	respBody, statusCode, err := c.doRequest(ctx, http.MethodGet, path, nil)
	if err != nil {
		return false, err
	}
	if statusCode == http.StatusNotFound {
		return false, nil
	}
	if statusCode != http.StatusOK {
		return false, fmt.Errorf("failed to query user permissions at %s, status: %d, body: %s", basePath, statusCode, string(respBody))
	}

	var paged PagedResponse
	if err := json.Unmarshal(respBody, &paged); err != nil {
		return false, fmt.Errorf("failed to unmarshal permissions response: %w", err)
	}

	var perms []UserPermission
	if err := json.Unmarshal(paged.Values, &perms); err != nil {
		return false, fmt.Errorf("failed to unmarshal user permissions: %w", err)
	}

	for _, p := range perms {
		if strings.EqualFold(p.User.Name, username) || strings.EqualFold(p.User.Slug, username) {
			return true, nil
		}
	}
	return false, nil
}

// hasGroupInheritedPermission checks if a user belongs to any Bitbucket user group that has
// permission on the project (or repository). Returns false, nil if the admin group membership
// endpoint is not accessible with the current credentials.
func (c *Client) hasGroupInheritedPermission(ctx context.Context, projectKey, repoSlug, username string) (bool, error) {
	paths := []string{
		fmt.Sprintf("/rest/api/1.0/projects/%s/permissions/groups?limit=100", url.PathEscape(projectKey)),
	}
	if repoSlug != "" {
		paths = append(paths, fmt.Sprintf("/rest/api/1.0/projects/%s/repos/%s/permissions/groups?limit=100",
			url.PathEscape(projectKey), url.PathEscape(repoSlug)))
	}

	seenGroups := make(map[string]struct{})
	var groupNames []string
	for _, p := range paths {
		respBody, statusCode, err := c.doRequest(ctx, http.MethodGet, p, nil)
		if err != nil {
			return false, err
		}
		if statusCode == http.StatusNotFound || statusCode == http.StatusForbidden || statusCode == http.StatusUnauthorized {
			continue
		}
		if statusCode != http.StatusOK {
			return false, fmt.Errorf("failed to query group permissions at %s, status: %d, body: %s", p, statusCode, string(respBody))
		}

		var paged PagedResponse
		if err := json.Unmarshal(respBody, &paged); err != nil {
			return false, fmt.Errorf("failed to unmarshal group permissions response: %w", err)
		}

		var perms []GroupPermission
		if err := json.Unmarshal(paged.Values, &perms); err != nil {
			return false, fmt.Errorf("failed to unmarshal group permissions: %w", err)
		}
		for _, gp := range perms {
			if _, ok := seenGroups[gp.Group.Name]; !ok && gp.Group.Name != "" {
				seenGroups[gp.Group.Name] = struct{}{}
				groupNames = append(groupNames, gp.Group.Name)
			}
		}
	}

	for _, groupName := range groupNames {
		memberPath := fmt.Sprintf("/rest/api/1.0/admin/groups/more-members?context=%s&filter=%s&limit=100",
			url.QueryEscape(groupName), url.QueryEscape(username))
		respBody, statusCode, err := c.doRequest(ctx, http.MethodGet, memberPath, nil)
		if err != nil {
			return false, err
		}
		if statusCode == http.StatusUnauthorized || statusCode == http.StatusForbidden || statusCode == http.StatusNotFound {
			// Operator token may only have PROJECT_ADMIN rather than SYS_ADMIN; skip group membership check gracefully.
			continue
		}
		if statusCode != http.StatusOK {
			return false, fmt.Errorf("failed to check group membership for %q, status: %d, body: %s", groupName, statusCode, string(respBody))
		}

		var paged PagedResponse
		if err := json.Unmarshal(respBody, &paged); err != nil {
			return false, fmt.Errorf("failed to unmarshal group members response: %w", err)
		}

		var members []User
		if err := json.Unmarshal(paged.Values, &members); err != nil {
			return false, fmt.Errorf("failed to unmarshal group members: %w", err)
		}
		for _, m := range members {
			if strings.EqualFold(m.Name, username) || strings.EqualFold(m.Slug, username) {
				return true, nil
			}
		}
	}

	return false, nil
}

// CheckUserProjectPermission verifies that a user exists in Bitbucket and has permission
// on the target project (or repository). Users without project access cannot be added to
// reviewer groups or default reviewer rules.
func (c *Client) CheckUserProjectPermission(ctx context.Context, projectKey, repoSlug, username string) (*UserPermissionResult, error) {
	user, err := c.GetUser(ctx, username)
	if err != nil {
		if errors.Is(err, ErrUserNotFound) {
			return &UserPermissionResult{
				Username:      username,
				HasPermission: false,
				Reason:        "user not found in Bitbucket",
			}, nil
		}
		return nil, err
	}

	project, err := c.GetProject(ctx, projectKey)
	if err != nil {
		return nil, err
	}
	if project.Public {
		return &UserPermissionResult{
			Username:      username,
			User:          user,
			HasPermission: true,
		}, nil
	}

	projPermPath := fmt.Sprintf("/rest/api/1.0/projects/%s/permissions/users", url.PathEscape(projectKey))
	hasPerm, err := c.hasDirectUserPermission(ctx, projPermPath, username)
	if err != nil {
		return nil, err
	}
	if hasPerm {
		return &UserPermissionResult{
			Username:      username,
			User:          user,
			HasPermission: true,
		}, nil
	}

	if repoSlug != "" {
		repoPermPath := fmt.Sprintf("/rest/api/1.0/projects/%s/repos/%s/permissions/users",
			url.PathEscape(projectKey), url.PathEscape(repoSlug))
		hasRepoPerm, err := c.hasDirectUserPermission(ctx, repoPermPath, username)
		if err != nil {
			return nil, err
		}
		if hasRepoPerm {
			return &UserPermissionResult{
				Username:      username,
				User:          user,
				HasPermission: true,
			}, nil
		}
	}

	hasGroupPerm, err := c.hasGroupInheritedPermission(ctx, projectKey, repoSlug, username)
	if err != nil {
		return nil, err
	}
	if hasGroupPerm {
		return &UserPermissionResult{
			Username:      username,
			User:          user,
			HasPermission: true,
		}, nil
	}

	return &UserPermissionResult{
		Username:      username,
		User:          user,
		HasPermission: false,
		Reason:        fmt.Sprintf("user does not have permission on Bitbucket project %q", projectKey),
	}, nil
}

// --- Pull Request Operations ---

// PullRequestRef represents a branch reference on a Bitbucket pull request.
type PullRequestRef struct {
	ID         string `json:"id"`
	DisplayID  string `json:"displayId"`
	Repository struct {
		Slug    string `json:"slug"`
		Project struct {
			Key string `json:"key"`
		} `json:"project"`
	} `json:"repository"`
}

// PullRequest represents a Bitbucket Data Center pull request.
type PullRequest struct {
	ID          int64          `json:"id"`
	Version     int            `json:"version"`
	Title       string         `json:"title"`
	State       string         `json:"state"`
	CreatedDate int64          `json:"createdDate"`
	UpdatedDate int64          `json:"updatedDate"`
	FromRef     PullRequestRef `json:"fromRef"`
	ToRef       PullRequestRef `json:"toRef"`
}

// ListPullRequests lists all pull requests for a repository in the given state (e.g. "OPEN") across all pages.
func (c *Client) ListPullRequests(ctx context.Context, projectKey, repoSlug, state string) ([]PullRequest, error) {
	if state == "" {
		state = "OPEN"
	}
	basePath := fmt.Sprintf("/rest/api/1.0/projects/%s/repos/%s/pull-requests",
		url.PathEscape(projectKey), url.PathEscape(repoSlug))

	var allPRs []PullRequest
	start := 0
	for {
		path := fmt.Sprintf("%s?state=%s&start=%d&limit=100", basePath, url.QueryEscape(state), start)
		respBody, statusCode, err := c.doRequest(ctx, http.MethodGet, path, nil)
		if err != nil {
			return nil, err
		}
		if statusCode != http.StatusOK {
			return nil, fmt.Errorf("failed to list pull requests, status: %d, body: %s", statusCode, string(respBody))
		}

		var paged PagedResponse
		if err := json.Unmarshal(respBody, &paged); err != nil {
			return nil, fmt.Errorf("failed to unmarshal paged PR response: %w", err)
		}

		var prs []PullRequest
		if err := json.Unmarshal(paged.Values, &prs); err != nil {
			return nil, fmt.Errorf("failed to unmarshal pull requests: %w", err)
		}
		allPRs = append(allPRs, prs...)

		if paged.IsLastPage || len(prs) == 0 {
			break
		}
		if paged.NextPageStart > start {
			start = paged.NextPageStart
		} else {
			start += len(prs)
		}
	}

	return allPRs, nil
}

// AddPullRequestComment posts a comment on a pull request.
func (c *Client) AddPullRequestComment(ctx context.Context, projectKey, repoSlug string, prID int64, text string) error {
	path := fmt.Sprintf("/rest/api/1.0/projects/%s/repos/%s/pull-requests/%d/comments",
		url.PathEscape(projectKey), url.PathEscape(repoSlug), prID)
	body := map[string]string{"text": text}

	respBody, statusCode, err := c.doRequest(ctx, http.MethodPost, path, body)
	if err != nil {
		return err
	}
	if statusCode != http.StatusOK && statusCode != http.StatusCreated {
		return fmt.Errorf("failed to add comment to PR #%d, status: %d, body: %s", prID, statusCode, string(respBody))
	}
	return nil
}

// DeclinePullRequest declines (closes) a pull request in Bitbucket Data Center.
func (c *Client) DeclinePullRequest(ctx context.Context, projectKey, repoSlug string, prID int64, version int) error {
	path := fmt.Sprintf("/rest/api/1.0/projects/%s/repos/%s/pull-requests/%d/decline?version=%d",
		url.PathEscape(projectKey), url.PathEscape(repoSlug), prID, version)
	body := map[string]int{"version": version}

	respBody, statusCode, err := c.doRequest(ctx, http.MethodPost, path, body)
	if err != nil {
		return err
	}
	if statusCode != http.StatusOK {
		return fmt.Errorf("failed to decline PR #%d, status: %d, body: %s", prID, statusCode, string(respBody))
	}
	return nil
}

// DeleteBranch deletes a branch in a Bitbucket Data Center repository using the branch-utils API.
func (c *Client) DeleteBranch(ctx context.Context, projectKey, repoSlug, branchRef string) error {
	path := fmt.Sprintf("/rest/branch-utils/1.0/projects/%s/repos/%s/branches",
		url.PathEscape(projectKey), url.PathEscape(repoSlug))
	body := map[string]any{
		"name":   branchRef,
		"dryRun": false,
	}

	respBody, statusCode, err := c.doRequest(ctx, http.MethodDelete, path, body)
	if err != nil {
		return err
	}
	if statusCode != http.StatusNoContent && statusCode != http.StatusOK && statusCode != http.StatusNotFound {
		return fmt.Errorf("failed to delete branch %q, status: %d, body: %s", branchRef, statusCode, string(respBody))
	}
	return nil
}

// Branch represents a Git branch in a Bitbucket Data Center repository.
type Branch struct {
	ID           string `json:"id"`
	DisplayID    string `json:"displayId"`
	LatestCommit string `json:"latestCommit"`
	IsDefault    bool   `json:"isDefault"`
}

// Commit represents a Git commit in a Bitbucket Data Center repository.
type Commit struct {
	ID                 string `json:"id"`
	AuthorTimestamp    int64  `json:"authorTimestamp"`
	CommitterTimestamp int64  `json:"committerTimestamp"`
}

// ListBranches lists all branches in a repository across all pages.
func (c *Client) ListBranches(ctx context.Context, projectKey, repoSlug string) ([]Branch, error) {
	basePath := fmt.Sprintf("/rest/api/1.0/projects/%s/repos/%s/branches",
		url.PathEscape(projectKey), url.PathEscape(repoSlug))

	var allBranches []Branch
	start := 0
	for {
		path := fmt.Sprintf("%s?start=%d&limit=100", basePath, start)
		respBody, statusCode, err := c.doRequest(ctx, http.MethodGet, path, nil)
		if err != nil {
			return nil, err
		}
		if statusCode != http.StatusOK {
			return nil, fmt.Errorf("failed to list branches, status: %d, body: %s", statusCode, string(respBody))
		}

		var paged PagedResponse
		if err := json.Unmarshal(respBody, &paged); err != nil {
			return nil, fmt.Errorf("failed to unmarshal paged branches response: %w", err)
		}

		var branches []Branch
		if err := json.Unmarshal(paged.Values, &branches); err != nil {
			return nil, fmt.Errorf("failed to unmarshal branches: %w", err)
		}
		allBranches = append(allBranches, branches...)

		if paged.IsLastPage || len(branches) == 0 {
			break
		}
		if paged.NextPageStart > start {
			start = paged.NextPageStart
		} else {
			start += len(branches)
		}
	}

	return allBranches, nil
}

// GetCommit retrieves commit metadata (including author/committer timestamps in epoch ms).
func (c *Client) GetCommit(ctx context.Context, projectKey, repoSlug, commitID string) (*Commit, error) {
	path := fmt.Sprintf("/rest/api/1.0/projects/%s/repos/%s/commits/%s",
		url.PathEscape(projectKey), url.PathEscape(repoSlug), url.PathEscape(commitID))

	respBody, statusCode, err := c.doRequest(ctx, http.MethodGet, path, nil)
	if err != nil {
		return nil, err
	}
	if statusCode != http.StatusOK {
		return nil, fmt.Errorf("failed to get commit %q, status: %d, body: %s", commitID, statusCode, string(respBody))
	}

	var commit Commit
	if err := json.Unmarshal(respBody, &commit); err != nil {
		return nil, fmt.Errorf("failed to unmarshal commit response: %w", err)
	}
	return &commit, nil
}
