package ci

import (
	"testing"
)

func TestBuildHistoryStartTimeDescending(t *testing.T) {
	runs := newestBuildRuns([]Run{
		{ID: 9, CreatedAt: "2026-01-01T00:00:00Z", UpdatedAt: "2026-01-03T00:00:00Z"},
		{ID: 10, CreatedAt: "2026-01-02T00:00:00Z"},
		{ID: 11, CreatedAt: "2026-01-02T00:00:00Z"},
	})
	if runs[0].ID != 11 || runs[1].ID != 10 || runs[2].ID != 9 {
		t.Fatal(runs)
	}
}
