package ci

import (
	"testing"
	"time"
)

func TestJenkinsBuildPath(t *testing.T) {
	job, name, jobURL, n, err := parseJenkinsBuildPath("/job/team/job/repo/job/feature%2Ffoo/8/")
	if err != nil || job != "team/repo/feature/foo" || name != "feature/foo" || jobURL != "/job/team/job/repo/job/feature%2Ffoo" || n != 8 {
		t.Fatalf("%q %q %q %d %v", job, name, jobURL, n, err)
	}
	job, name, jobURL, n, err = parseJenkinsBuildPath("/job/team/job/repo/12")
	if err != nil || job != "team/repo" || name != "repo" || jobURL != "/job/team/job/repo" || n != 12 {
		t.Fatalf("%q %q %q %d %v", job, name, jobURL, n, err)
	}
	if _, _, jobURL, n, err = parseJenkinsBuildPath("/jenkins/job/team/job/repo/12/"); err != nil || jobURL != "/jenkins/job/team/job/repo" || n != 12 {
		t.Fatalf("%q %d %v", jobURL, n, err)
	}
	if !underBase("https://ci.example.com/jenkins", "https://ci.example.com/jenkins/job/x/1/") {
		t.Fatal("context path rejected")
	}
	if underBase("https://ci.example.com/jenkins", "https://ci.example.com/other/job/x/1/") {
		t.Fatal("foreign context path accepted")
	}
	if underBase("https://ci.example.com/jenkins", "https://evil.example.com/jenkins/job/x/1/") {
		t.Fatal("foreign host accepted")
	}
	for _, s := range []string{"/job/team/job/repo/job/main/lastBuild/", "/12/"} {
		if _, _, _, _, err := parseJenkinsBuildPath(s); err == nil {
			t.Fatalf("accepted %q", s)
		}
	}
}

func TestJenkinsSubsecondBuildDuration(t *testing.T) {
	b := JenkinsBuild{Timestamp: 1700000000299, Duration: 148, Result: "SUCCESS"}
	end, err := time.Parse(time.RFC3339Nano, b.finishedAt())
	if err != nil || end.UnixMilli()-b.Timestamp != b.Duration {
		t.Fatalf("finishedAt=%s, err=%v", b.finishedAt(), err)
	}
	b.Building = true
	if b.finishedAt() != "" {
		t.Fatal("running build has a finish time")
	}
}
