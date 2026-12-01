package shell

import (
	"slices"
	"testing"
)

func TestHostEnv(t *testing.T) {
	got := hostEnv([]string{
		"LANG=de_CH.UTF-8", "LC_CTYPE=UTF-8", "LANGUAGE=de:en", "LC_EMPTY=",
		"http_proxy=http://127.0.0.1:3128", "HTTPS_PROXY=localhost:8080", "all_proxy=socks5://[::1]:1080",
		"ftp_proxy=http://proxy.example:3128/", "no_proxy=.internal", "NO_PROXY=.internal",
		"PATH=/opt/homebrew/bin", "HOME=/Users/someone", "=C:=C:\\", "LC_BAD-NAME=x",
	})
	want := []string{
		"LANG=de_CH.UTF-8", "LC_CTYPE=UTF-8", "LANGUAGE=de:en",
		"http_proxy=http://192.168.127.254:3128", "HTTPS_PROXY=192.168.127.254:8080",
		"all_proxy=socks5://192.168.127.254:1080", "ftp_proxy=http://proxy.example:3128/",
		"no_proxy=.internal," + guestLocal, "NO_PROXY=.internal," + guestLocal,
	}
	if !slices.Equal(got, want) {
		t.Errorf("hostEnv:\n got %q\nwant %q", got, want)
	}
	if got := hostEnv([]string{"no_proxy=example.com"}); !slices.Equal(got, []string{"no_proxy=example.com", "NO_PROXY=example.com"}) {
		t.Errorf("no_proxy without a proxy: %q", got)
	}
	if got := hostEnv([]string{"TERM=xterm", "SSH_AUTH_SOCK=/tmp/agent"}); len(got) != 0 {
		t.Errorf("unrelated variables passed: %q", got)
	}
}
