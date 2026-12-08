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
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestCreateReviewerGroup(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("expected POST, got %s", r.Method)
		}
		expectedPath := "/rest/api/1.0/projects/PROJ/repos/my-repo/settings/reviewer-groups"
		if r.URL.Path != expectedPath {
			t.Errorf("expected path %s, got %s", expectedPath, r.URL.Path)
		}

		var reqBody ReviewerGroup
		if err := json.NewDecoder(r.Body).Decode(&reqBody); err != nil {
			t.Fatalf("failed to decode request body: %v", err)
		}
		if reqBody.Name != "test-group" {
			t.Errorf("expected group name 'test-group', got %q", reqBody.Name)
		}

		resp := ReviewerGroup{
			ID:        1,
			Name:      reqBody.Name,
			Reviewers: reqBody.Reviewers,
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		json.NewEncoder(w).Encode(resp)
	}))
	defer server.Close()

	client := NewClient(server.URL, "admin", "password")
	group := &ReviewerGroup{
		Name: "test-group",
		Reviewers: []ReviewerUser{
			{Name: "user1"},
			{Name: "user2"},
		},
	}

	created, err := client.CreateReviewerGroup(context.Background(), "PROJ", "my-repo", group)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if created.ID != 1 {
		t.Errorf("expected ID 1, got %d", created.ID)
	}
	if created.Name != "test-group" {
		t.Errorf("expected name 'test-group', got %q", created.Name)
	}
}

func TestDeleteReviewerGroup(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodDelete {
			t.Errorf("expected DELETE, got %s", r.Method)
		}
		expectedPath := "/rest/api/1.0/projects/PROJ/repos/my-repo/settings/reviewer-groups/42"
		if r.URL.Path != expectedPath {
			t.Errorf("expected path %s, got %s", expectedPath, r.URL.Path)
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()

	client := NewClient(server.URL, "admin", "password")
	err := client.DeleteReviewerGroup(context.Background(), "PROJ", "my-repo", 42)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestGetReviewerGroupNotFound(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()

	client := NewClient(server.URL, "admin", "password")
	group, err := client.GetReviewerGroup(context.Background(), "PROJ", "my-repo", 999)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if group != nil {
		t.Errorf("expected nil group for not found, got %+v", group)
	}
}

func TestCreateDefaultReviewerCondition(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("expected POST, got %s", r.Method)
		}

		var reqBody DefaultReviewerCondition
		if err := json.NewDecoder(r.Body).Decode(&reqBody); err != nil {
			t.Fatalf("failed to decode request body: %v", err)
		}

		resp := reqBody
		resp.ID = 10
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		json.NewEncoder(w).Encode(resp)
	}))
	defer server.Close()

	client := NewClient(server.URL, "admin", "password")
	condition := &DefaultReviewerCondition{
		SourceMatcher: RefMatcher{
			ID:   "any",
			Type: RefMatcherType{ID: "ANY_REF"},
		},
		TargetMatcher: RefMatcher{
			ID:   "refs/heads/main",
			Type: RefMatcherType{ID: "BRANCH"},
		},
		Reviewers: []ReviewerRef{
			{ID: 1},
		},
		RequiredApprovals: 1,
	}

	created, err := client.CreateDefaultReviewerCondition(context.Background(), "PROJ", "my-repo", condition)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if created.ID != 10 {
		t.Errorf("expected ID 10, got %d", created.ID)
	}
}

func TestProjectLevelReviewerGroupPath(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		expectedPath := "/rest/api/1.0/projects/PROJ/settings/reviewer-groups"
		if r.URL.Path != expectedPath {
			t.Errorf("expected path %s, got %s", expectedPath, r.URL.Path)
		}
		resp := ReviewerGroup{ID: 1, Name: "project-group"}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(resp)
	}))
	defer server.Close()

	client := NewClient(server.URL, "admin", "password")
	_, err := client.CreateReviewerGroup(context.Background(), "PROJ", "", &ReviewerGroup{Name: "project-group"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestBearerTokenAuth(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("Authorization")
		if auth != "Bearer my-secret-token" {
			t.Errorf("expected Bearer token header, got %q", auth)
		}
		resp := ReviewerGroup{ID: 1, Name: "token-group"}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(resp)
	}))
	defer server.Close()

	client := NewClientWithConfig(ClientConfig{
		BaseURL: server.URL + "/",
		Token:   "my-secret-token",
	})
	_, err := client.CreateReviewerGroup(context.Background(), "PROJ", "repo", &ReviewerGroup{Name: "token-group"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestFindReviewerGroupByNamePaginated(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		start := r.URL.Query().Get("start")
		if start == "" || start == "0" {
			json.NewEncoder(w).Encode(map[string]any{
				"size":          1,
				"limit":         100,
				"start":         0,
				"isLastPage":    false,
				"nextPageStart": 1,
				"values": []ReviewerGroup{
					{ID: 10, Name: "other-group"},
				},
			})
			return
		}
		json.NewEncoder(w).Encode(map[string]any{
			"size":       1,
			"limit":      100,
			"start":      1,
			"isLastPage": true,
			"values": []ReviewerGroup{
				{ID: 42, Name: "tenant-alpha", Reviewers: []ReviewerUser{{Name: "alice"}}},
			},
		})
	}))
	defer server.Close()

	client := NewClient(server.URL, "admin", "password")
	group, err := client.FindReviewerGroupByName(context.Background(), "PROJ", "repo", "tenant-alpha")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if group == nil || group.ID != 42 {
		t.Fatalf("expected group ID 42, got %+v", group)
	}

	missing, err := client.FindReviewerGroupByName(context.Background(), "PROJ", "repo", "non-existent")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if missing != nil {
		t.Fatalf("expected nil for missing group, got %+v", missing)
	}
}

func TestCheckUserProjectPermission(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/rest/api/1.0/users/alice", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(User{ID: 1, Name: "alice", Slug: "alice"})
	})
	mux.HandleFunc("/rest/api/1.0/users/bob", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(User{ID: 2, Name: "bob", Slug: "bob"})
	})
	mux.HandleFunc("/rest/api/1.0/users/ghost", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	})
	mux.HandleFunc("/rest/api/1.0/projects/PROJ", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(Project{Key: "PROJ", Name: "Project", Public: false})
	})
	mux.HandleFunc("/rest/api/1.0/projects/PROJ/permissions/users", func(w http.ResponseWriter, r *http.Request) {
		filter := r.URL.Query().Get("filter")
		var values []UserPermission
		if filter == "alice" {
			values = append(values, UserPermission{User: User{ID: 1, Name: "alice", Slug: "alice"}, Permission: "PROJECT_WRITE"})
		}
		json.NewEncoder(w).Encode(map[string]any{"isLastPage": true, "values": values})
	})
	mux.HandleFunc("/rest/api/1.0/projects/PROJ/repos/repo/permissions/users", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"isLastPage": true, "values": []UserPermission{}})
	})
	mux.HandleFunc("/rest/api/1.0/projects/PROJ/permissions/groups", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"isLastPage": true, "values": []GroupPermission{}})
	})
	mux.HandleFunc("/rest/api/1.0/projects/PROJ/repos/repo/permissions/groups", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"isLastPage": true, "values": []GroupPermission{}})
	})

	server := httptest.NewServer(mux)
	defer server.Close()

	client := NewClient(server.URL, "admin", "password")

	// Alice has direct project permission
	res, err := client.CheckUserProjectPermission(context.Background(), "PROJ", "repo", "alice")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !res.HasPermission || res.User == nil || res.User.ID != 1 {
		t.Errorf("expected alice to have permission, got %+v", res)
	}

	// Bob exists but lacks project permission
	res, err = client.CheckUserProjectPermission(context.Background(), "PROJ", "repo", "bob")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.HasPermission {
		t.Errorf("expected bob to lack permission, got %+v", res)
	}

	// Ghost does not exist
	res, err = client.CheckUserProjectPermission(context.Background(), "PROJ", "repo", "ghost")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.HasPermission {
		t.Errorf("expected ghost to lack permission, got %+v", res)
	}
}

func TestPullRequestCleanupAPIs(t *testing.T) {
	declined := false
	commented := false
	branchDeleted := false

	mux := http.NewServeMux()
	mux.HandleFunc("/rest/api/1.0/projects/PROJ/repos/repo/pull-requests", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{
			"isLastPage": true,
			"values": []map[string]any{
				{
					"id":          101,
					"version":     3,
					"title":       "tenant-alpha feature",
					"state":       "OPEN",
					"createdDate": 1700000000000,
					"updatedDate": 1700000000000,
					"fromRef": map[string]any{
						"id":        "refs/heads/feature/tenant-alpha",
						"displayId": "feature/tenant-alpha",
						"repository": map[string]any{
							"slug":    "repo",
							"project": map[string]any{"key": "PROJ"},
						},
					},
				},
			},
		})
	})
	mux.HandleFunc("/rest/api/1.0/projects/PROJ/repos/repo/pull-requests/101/comments", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			commented = true
			w.WriteHeader(http.StatusCreated)
		}
	})
	mux.HandleFunc("/rest/api/1.0/projects/PROJ/repos/repo/pull-requests/101/decline", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Query().Get("version") == "3" {
			declined = true
			w.WriteHeader(http.StatusOK)
		}
	})
	mux.HandleFunc("/rest/branch-utils/1.0/projects/PROJ/repos/repo/branches", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete {
			branchDeleted = true
			w.WriteHeader(http.StatusNoContent)
		}
	})

	server := httptest.NewServer(mux)
	defer server.Close()

	client := NewClient(server.URL, "admin", "password")
	prs, err := client.ListPullRequests(context.Background(), "PROJ", "repo", "OPEN")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(prs) != 1 || prs[0].ID != 101 || prs[0].FromRef.DisplayID != "feature/tenant-alpha" {
		t.Fatalf("unexpected PRs: %+v", prs)
	}

	if err := client.AddPullRequestComment(context.Background(), "PROJ", "repo", 101, "auto-declined"); err != nil {
		t.Fatalf("unexpected error adding comment: %v", err)
	}
	if err := client.DeclinePullRequest(context.Background(), "PROJ", "repo", 101, 3); err != nil {
		t.Fatalf("unexpected error declining PR: %v", err)
	}
	if err := client.DeleteBranch(context.Background(), "PROJ", "repo", prs[0].FromRef.ID); err != nil {
		t.Fatalf("unexpected error deleting branch: %v", err)
	}

	if !commented || !declined || !branchDeleted {
		t.Errorf("expected all cleanup calls, got commented=%v declined=%v branchDeleted=%v", commented, declined, branchDeleted)
	}
}

func TestListBranchesAndGetCommit(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/rest/api/1.0/projects/PROJ/repos/repo/branches", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{
			"isLastPage": true,
			"values": []Branch{
				{ID: "refs/heads/main", DisplayID: "main", LatestCommit: "abc123", IsDefault: true},
				{ID: "refs/heads/drone/D-ADAK8S-1/alpha-feat", DisplayID: "drone/D-ADAK8S-1/alpha-feat", LatestCommit: "def456", IsDefault: false},
			},
		})
	})
	mux.HandleFunc("/rest/api/1.0/projects/PROJ/repos/repo/commits/def456", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(Commit{ID: "def456", AuthorTimestamp: 1700000000000, CommitterTimestamp: 1700000000000})
	})

	server := httptest.NewServer(mux)
	defer server.Close()

	client := NewClient(server.URL, "admin", "password")
	branches, err := client.ListBranches(context.Background(), "PROJ", "repo")
	if err != nil {
		t.Fatalf("unexpected error listing branches: %v", err)
	}
	if len(branches) != 2 || !branches[0].IsDefault || branches[1].LatestCommit != "def456" {
		t.Fatalf("unexpected branches: %+v", branches)
	}

	commit, err := client.GetCommit(context.Background(), "PROJ", "repo", "def456")
	if err != nil {
		t.Fatalf("unexpected error getting commit: %v", err)
	}
	if commit.CommitterTimestamp != 1700000000000 {
		t.Errorf("expected committerTimestamp 1700000000000, got %d", commit.CommitterTimestamp)
	}
}
