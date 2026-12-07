package addlink

import (
	"strings"
	"testing"
)

func TestParseAcceptsGoodLinks(t *testing.T) {
	for _, c := range []struct {
		link string
		want Offer
	}{
		{"re-psn://add?server=play.example.org", Offer{"play.example.org:36100", ""}},
		{"re-psn://add?server=play.example.org&port=36100", Offer{"play.example.org:36100", ""}},
		{"re-psn://add?server=play.example.org&port=1&name=Friends", Offer{"play.example.org:1", "Friends"}},
		{"re-psn://add/?server=play.example.org&port=65535", Offer{"play.example.org:65535", ""}},
		{"RE-PSN://ADD?server=Play.Example.ORG.", Offer{"play.example.org:36100", ""}},
		{"re-psn://add?name=Friends%27+server&server=play.example.org", Offer{"play.example.org:36100", "Friends' server"}},
		{"re-psn://add?server=play.example.org&name=%20%20Caf%C3%A9%20", Offer{"play.example.org:36100", "Café"}},
		{"re-psn://add?server=play.example.org&name=", Offer{"play.example.org:36100", ""}},
		{"re-psn://add?server=192.0.2.10&port=36101", Offer{"192.0.2.10:36101", ""}},
		{"re-psn://add?server=%5B2001:db8::1%5D", Offer{"[2001:db8::1]:36100", ""}},
		{"re-psn://add?server=2001:DB8:0::1", Offer{"[2001:db8::1]:36100", ""}},
		{"re-psn://add?server=localhost", Offer{"localhost:36100", ""}},
		{"re-psn://add?server=a-b.c1.example", Offer{"a-b.c1.example:36100", ""}},
		{"re-psn://add?server=1.2.example.org", Offer{"1.2.example.org:36100", ""}},
		{"re-psn://add?server=0.example.org", Offer{"0.example.org:36100", ""}},
		{"re-psn://add?server=99999999999999999999.example.org", Offer{"99999999999999999999.example.org:36100", ""}},
		{"re-psn://add?server=0xbox.example.org", Offer{"0xbox.example.org:36100", ""}},
		{"re-psn://add?server=play.example.org&name=" + strings.Repeat("x", 64), Offer{"play.example.org:36100", strings.Repeat("x", 64)}},
	} {
		got, err := Parse(c.link)
		if err != nil || got != c.want {
			t.Errorf("Parse(%q) = %+v, %v; want %+v", c.link, got, err, c.want)
			continue
		}
		if err := Check(got); err != nil {
			t.Errorf("Check(%+v) after Parse(%q): %v", got, c.link, err)
		}
		if again, err := Parse(got.Link()); err != nil || again != got {
			t.Errorf("Parse(Link()) of %+v = %+v, %v", got, again, err)
		}
	}
}

func TestParseRefusesHostileLinks(t *testing.T) {
	long := "re-psn://add?server=" + strings.Repeat("a", MaxLinkBytes)
	for _, link := range []string{
		"",
		"play.example.org",
		"https://play.example.org/",
		"re-psn:",
		"re-psnx://add?server=play.example.org",
		"re-psn://join?server=play.example.org",
		"re-psn://connect?server=play.example.org",
		"re-psn://settings?server=play.example.org",
		"re-psn://add.example?server=play.example.org",
		"re-psn:add?server=play.example.org",
		"re-psn:///add?server=play.example.org",
		"re-psn://add/x?server=play.example.org",
		"re-psn://add/..%2F?server=play.example.org",
		"re-psn://user@add?server=play.example.org",
		"re-psn://user:pw@add?server=play.example.org",
		"re-psn://add:80?server=play.example.org",
		"re-psn://add?server=play.example.org#x",
		"re-psn://add?server=play.example.org#",
		"re-psn://add",
		"re-psn://add?",
		"re-psn://add?server=",
		"re-psn://add?server=play.example.org&server=other.example.org",
		"re-psn://add?server=play.example.org&port=1&port=2",
		"re-psn://add?server=play.example.org&join=1",
		"re-psn://add?server=play.example.org&status_url=https://x.example/",
		"re-psn://add?server=play.example.org;port=1",
		"re-psn://add?server=play.example.org&name=a%ZZ",
		"re-psn://add?server=play.example.org:36100",
		"re-psn://add?server=play.example.org/path",
		"re-psn://add?server=play.example.org%2Fpath",
		"re-psn://add?server=user%40play.example.org",
		"re-psn://add?server=play.example.org%00",
		"re-psn://add?server=play.example.org%0A",
		"re-psn://add?server=play_example.org",
		"re-psn://add?server=-play.example.org",
		"re-psn://add?server=play-.example.org",
		"re-psn://add?server=play..example.org",
		"re-psn://add?server=.",
		"re-psn://add?server=" + strings.Repeat("a", 64) + ".example",
		"re-psn://add?server=" + strings.Repeat("abcdefghi.", 26) + "example",
		"re-psn://add?server=127.1",
		"re-psn://add?server=0x7f.0.0.1",
		"re-psn://add?server=2130706433",
		"re-psn://add?server=010.0.0.1",
		"re-psn://add?server=0x7f000001",
		"re-psn://add?server=0X7F000001",
		"re-psn://add?server=127.0.0.0x1",
		"re-psn://add?server=127.0.0.0X1",
		"re-psn://add?server=0x7f.1",
		"re-psn://add?server=0x7f.0x0.0x0.0x1",
		"re-psn://add?server=0x7fffffffffffffffffff",
		"re-psn://add?server=0o17700000001",
		"re-psn://add?server=0b1.example.org",
		"re-psn://add?server=0x1f.example.org",
		"re-psn://add?server=017.example.org",
		"re-psn://add?server=0xffffffffffffffffffff.example.org",
		"re-psn://add?server=play.1example",
		"re-psn://add?server=%5B192.0.2.1%5D",
		"re-psn://add?server=fe80::1%25eth0",
		"re-psn://add?server=%5Bplay.example.org%5D",
		"re-psn://add?server=p%C3%A4y.example.org",
		"re-psn://add?server=xn--pay-0na.example.org%E2%80%AE",
		"re-psn://add?server=play.example.org&port=0",
		"re-psn://add?server=play.example.org&port=65536",
		"re-psn://add?server=play.example.org&port=036100",
		"re-psn://add?server=play.example.org&port=%2B80",
		"re-psn://add?server=play.example.org&port=-1",
		"re-psn://add?server=play.example.org&port=",
		"re-psn://add?server=play.example.org&port=99999999999999999999",
		"re-psn://add?server=play.example.org&port=80x",
		"re-psn://add?server=play.example.org&name=" + strings.Repeat("x", 65),
		"re-psn://add?server=play.example.org&name=a%0Ab",
		"re-psn://add?server=play.example.org&name=a%1Bb",
		"re-psn://add?server=play.example.org&name=%E2%80%AEevil",
		"re-psn://add?server=play.example.org&name=%E2%81%A6x",
		"re-psn://add?server=play.example.org&name=a%C2%A0b",
		"re-psn://add?server=play.example.org&name=%FF",
		"re-psn://add?server=play.example.org&name=a b",
		"re-psn://add?server=play.example.org&name=café",
		"re-psn://add?server=play.example.org\t",
		" re-psn://add?server=play.example.org",
		long,
	} {
		if got, err := Parse(link); err == nil {
			t.Errorf("Parse(%q) = %+v, want an error", link, got)
		}
	}
}

func TestIsLinkAndCheck(t *testing.T) {
	for s, want := range map[string]bool{"re-psn://add?server=x.example": true, "RE-PSN:x": true, "re-psn": false, "re-psn-app": false, "--browser": false, "ui": false} {
		if IsLink(s) != want {
			t.Errorf("IsLink(%q) != %v", s, want)
		}
	}
	for _, o := range []Offer{{}, {"play.example.org", ""}, {"Play.example.org:36100", ""}, {"play.example.org:036100", ""}, {"play.example.org:1", " x"}, {"play.example.org:1", "a\nb"}, {"0:0::1:1", ""}} {
		if Check(o) == nil {
			t.Errorf("Check(%+v) accepted an offer Parse never returns", o)
		}
	}
	if err := Check(Offer{"[::1]:36100", "Local"}); err != nil {
		t.Errorf("Check of a normal IPv6 offer: %v", err)
	}
}
