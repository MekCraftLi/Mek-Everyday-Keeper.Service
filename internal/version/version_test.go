package version

import "testing"

func TestVersionNonEmpty(t *testing.T) {
	if Version == "" {
		t.Fatal("Version must not be empty")
	}
	if ServiceName == "" {
		t.Fatal("ServiceName must not be empty")
	}
}
