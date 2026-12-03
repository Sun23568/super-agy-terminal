package naming

import "testing"

func TestDefaultName(t *testing.T) {
	cases := []struct {
		taken []string
		want  string
	}{
		{nil, "superTer"},
		{[]string{"superTer"}, "superTer-2"},
		{[]string{"superTer", "superTer-2"}, "superTer-3"},
	}
	for _, c := range cases {
		if got := DefaultName(`D:\project\superTer`, c.taken); got != c.want {
			t.Fatalf("taken=%v got %q want %q", c.taken, got, c.want)
		}
	}
}

func TestDefaultNameTrailingSlash(t *testing.T) {
	if got := DefaultName(`D:\project\superTer\`, nil); got != "superTer" {
		t.Fatalf("got %q", got)
	}
}

func TestDefaultNameDriveRoot(t *testing.T) {
	if got := DefaultName(`D:\`, nil); got != "D" {
		t.Fatalf("got %q", got)
	}
}
