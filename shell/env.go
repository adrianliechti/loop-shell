package shell

import (
	"net"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"

	"github.com/adrianliechti/roomette"
)

var proxyVars = map[string]bool{
	"http_proxy": true, "https_proxy": true, "ftp_proxy": true, "all_proxy": true,
	"HTTP_PROXY": true, "HTTPS_PROXY": true, "FTP_PROXY": true, "ALL_PROXY": true,
}

// guestLocal names what a proxy outside the guest cannot reach.
const guestLocal = "localhost,127.0.0.1,host.containers.internal,host.docker.internal"

var envName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// hostEnv returns the host's locale and proxy settings for a guest session.
// A proxy on the host's loopback is reached through the host address. With a
// proxy set, guest-local names bypass it.
func hostEnv(environ []string) []string {
	var env, noProxy []string
	proxied := false
	for _, kv := range environ {
		name, value, _ := strings.Cut(kv, "=")
		switch {
		case value == "" || !envName.MatchString(name):
			continue
		case name == "LANG" || name == "LANGUAGE" || strings.HasPrefix(name, "LC_"):
		case proxyVars[name]:
			value, proxied = guestProxy(value), true
		case name == "no_proxy" || name == "NO_PROXY":
			if !slices.Contains(noProxy, value) {
				noProxy = append(noProxy, value)
			}
			continue
		default:
			continue
		}
		env = append(env, name+"="+value)
	}
	if proxied {
		noProxy = append(noProxy, guestLocal)
	}
	if len(noProxy) > 0 {
		// Tools read one spelling or the other, so set both.
		list := strings.Join(noProxy, ",")
		env = append(env, "no_proxy="+list, "NO_PROXY="+list)
	}
	return env
}

func guestProxy(value string) string {
	raw, bare := value, !strings.Contains(value, "://")
	if bare {
		raw = "http://" + value
	}
	u, err := url.Parse(raw)
	if err != nil {
		return value
	}
	host := u.Hostname()
	if ip := net.ParseIP(host); host != "localhost" && (ip == nil || !ip.IsLoopback()) {
		return value
	}
	port := u.Port()
	u.Host = roomette.HostIP
	if port != "" {
		u.Host = net.JoinHostPort(roomette.HostIP, port)
	}
	if bare {
		return strings.TrimPrefix(u.String(), "http://")
	}
	return u.String()
}

func sessionEnv() []string { return hostEnv(os.Environ()) }
