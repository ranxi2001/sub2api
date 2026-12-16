//go:build unit

package service

import "testing"

func TestTeamCSVText(t *testing.T) {
	for _, raw := range []string{"=1+1", " \t+1", "\n-8", "\uFEFF@v", "\x00=hello"} {
		if got := teamCSVText(raw); got != "'"+raw {
			t.Errorf("unsafe %q", got)
		}
	}
	for _, raw := range []string{"", "王小明", "project-one", "key, name", "中文@model"} {
		if got := teamCSVText(raw); got != raw {
			t.Errorf("modified %q", got)
		}
	}
}
