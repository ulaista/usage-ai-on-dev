package textdiff

import "testing"

func TestUnifiedEqual(t *testing.T) {
	if got := Unified("a", "b", []byte("x\n"), []byte("x\n"), 3); got != "" {
		t.Fatalf("equal inputs must give empty diff, got %q", got)
	}
}

func TestUnifiedGolden(t *testing.T) {
	cases := []struct {
		name, a, b, want string
	}{
		{"create", "", "one\ntwo\n", "--- a\n+++ b\n@@ -0,0 +1,2 @@\n+one\n+two\n"},
		{"delete all", "one\n", "", "--- a\n+++ b\n@@ -1 +0,0 @@\n-one\n"},
		{"replace middle", "1\n2\n3\n4\n5\n", "1\n2\nX\n4\n5\n", "--- a\n+++ b\n@@ -2,3 +2,3 @@\n 2\n-3\n+X\n 4\n"},
		{"append", "1\n2\n", "1\n2\n3\n", "--- a\n+++ b\n@@ -2 +2,2 @@\n 2\n+3\n"},
		{"no trailing newline", "a\n", "a\nb", "--- a\n+++ b\n@@ -1 +1,2 @@\n a\n+b\n\\ No newline at end of file\n"},
		{
			"two hunks",
			"1\n2\n3\n4\n5\n6\n7\n8\n9\n",
			"X\n2\n3\n4\n5\n6\n7\n8\nY\n",
			"--- a\n+++ b\n@@ -1,2 +1,2 @@\n-1\n+X\n 2\n@@ -8,2 +8,2 @@\n 8\n-9\n+Y\n",
		},
		{
			"close changes merge",
			"1\n2\n3\n4\n",
			"X\n2\n3\nY\n",
			"--- a\n+++ b\n@@ -1,4 +1,4 @@\n-1\n+X\n 2\n 3\n-4\n+Y\n",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := Unified("a", "b", []byte(tc.a), []byte(tc.b), 1)
			if got != tc.want {
				t.Fatalf("diff mismatch\n got:\n%s\nwant:\n%s", got, tc.want)
			}
		})
	}
}
