package tasks

import "testing"

func TestShortRequestCutsOnAWord(t *testing.T) {
	for in, want := range map[string]string{
		"# costdev daily catalog maintenance\n\nYou are the maintainer": "costdev daily catalog maintenance",
		"check the deploy":                         "check the deploy",
		"  check the   deploy \n then report back": "check the deploy",
		"look at the failing integration tests on the main branch and fix whatever broke them": "look at the failing integration tests on the main…",
	} {
		if got := shortRequest(in); got != want {
			t.Errorf("%q: got %q", in, got)
		}
	}
}

func TestUniqueOfNothingIsAnEmptyList(t *testing.T) {
	if got := Unique(nil); got == nil || len(got) != 0 {
		t.Errorf("Unique(nil) = %#v", got)
	}
}
