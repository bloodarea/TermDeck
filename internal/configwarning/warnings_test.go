package configwarning

import (
	"strings"
	"testing"
)

func TestSummarizeGroupsKindsAndHandlesLongText(t *testing.T) {
	token := "gh" + "p_" + "FAKE12345678901234567890123456789012"
	warnings := Summarize(map[string]string{"command": token + " " + token, "empty": ""})
	if len(warnings) != 1 || warnings[0].Field != "command" || warnings[0].Kind != "github_token" || warnings[0].Count != 2 {
		t.Fatal("sensitive matches were not summarized")
	}
	_ = Summarize(map[string]string{"script": strings.Repeat("x", (64<<10)+1)})
	if got := Summarize(map[string]string{"clean": ""}); len(got) != 0 {
		t.Fatal("empty input produced warnings")
	}
}
