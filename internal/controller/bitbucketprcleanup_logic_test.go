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
	"regexp"
	"testing"
	"time"

	bitbucketv1alpha1 "github.com/ada/adak8s-bb-operator/api/v1alpha1"
)

func TestParseCleanupDuration(t *testing.T) {
	tests := []struct {
		input   string
		want    time.Duration
		wantErr bool
	}{
		{input: "7d", want: 7 * 24 * time.Hour},
		{input: "168h", want: 168 * time.Hour},
		{input: "30m", want: 30 * time.Minute},
		{input: "0d", wantErr: true},
		{input: "-1h", wantErr: true},
		{input: "", wantErr: true},
		{input: "abc", wantErr: true},
	}

	for _, tc := range tests {
		got, err := parseCleanupDuration(tc.input)
		if tc.wantErr {
			if err == nil {
				t.Errorf("parseCleanupDuration(%q) expected error, got %v", tc.input, got)
			}
			continue
		}
		if err != nil {
			t.Errorf("parseCleanupDuration(%q) unexpected error: %v", tc.input, err)
			continue
		}
		if got != tc.want {
			t.Errorf("parseCleanupDuration(%q) = %v, want %v", tc.input, got, tc.want)
		}
	}
}

func TestMatchesSourceBranch(t *testing.T) {
	re := regexp.MustCompile(`^feature/tenant-[0-9]+/.*`)

	if !matchesSourceBranch("feature/tenant-alpha/fix-bug", "tenant-alpha", bitbucketv1alpha1.BranchMatchContains, nil) {
		t.Error("expected Contains match")
	}
	if matchesSourceBranch("feature/other/fix-bug", "tenant-alpha", bitbucketv1alpha1.BranchMatchContains, nil) {
		t.Error("did not expect Contains match")
	}
	if !matchesSourceBranch("tenant-alpha/fix-bug", "tenant-alpha/", bitbucketv1alpha1.BranchMatchPrefix, nil) {
		t.Error("expected Prefix match")
	}
	if !matchesSourceBranch("feature/tenant-123/add-api", "", bitbucketv1alpha1.BranchMatchRegex, re) {
		t.Error("expected Regex match")
	}

	globRe, err := compileGlobPattern("drone/D-ADAK8S-*/alpha-*")
	if err != nil {
		t.Fatalf("compileGlobPattern failed: %v", err)
	}
	if !matchesSourceBranch("drone/D-ADAK8S-123/alpha-fix-bug", "", bitbucketv1alpha1.BranchMatchGlob, globRe) {
		t.Error("expected Glob match for drone/D-ADAK8S-123/alpha-fix-bug")
	}
	if matchesSourceBranch("drone/D-ADAK8S-123/beta-fix-bug", "", bitbucketv1alpha1.BranchMatchGlob, globRe) {
		t.Error("did not expect Glob match for beta tenant")
	}
	if matchesSourceBranch("drone/D-ADAK8S-123/other/alpha-fix-bug", "", bitbucketv1alpha1.BranchMatchGlob, globRe) {
		t.Error("did not expect single * to cross slash")
	}
}
