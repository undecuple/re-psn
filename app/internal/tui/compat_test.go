package tui

import "testing"

func TestCompatShort(t *testing.T) {
	for in, want := range map[string]string{
		"":                 "",
		"b7":               "b7",
		"0123456789abcdef": "01234567",
		"\x1b[2J01234567x": "[2J01234",
		"\xff\xfeabc":      "abc",
	} {
		if got := CompatShort(in); got != want {
			t.Errorf("CompatShort(%q) = %q, want %q", in, got, want)
		}
	}
}

// The public room feed's compat_key is kept, cleaned and capped at 64 characters; a feed without it (a server before
// compatibility keys) gives an empty key.
func TestPartnerFeedCompatKey(t *testing.T) {
	long := ""
	for len(long) < 80 {
		long += "0123456789"
	}
	feed, err := decodePartnerRooms([]byte(`{"version":"0.13.0","clients":2,"rooms":[` +
		`{"id":1,"title":"NPWR00001_00","label":"Game","max":2,"members":["a"],"age":"1s","compat_key":"b7-‮3f9a"},` +
		`{"id":2,"title":"NPWR00001_00","label":"Game","max":2,"members":["b"],"age":"1s","compat_key":"` + long + `"},` +
		`{"id":3,"title":"NPWR00001_00","label":"Game","max":2,"members":["c"],"age":"1s"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if got := feed.Rooms[0].Compat; got != "b7-3f9a" {
		t.Errorf("room 1 key %q, want the bidi control removed", got)
	}
	if got := feed.Rooms[1].Compat; got != long[:64] {
		t.Errorf("room 2 key %q, want the first 64 characters", got)
	}
	if got := feed.Rooms[2].Compat; got != "" {
		t.Errorf("room 3 key %q, want none", got)
	}
}
