package main

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/netproxy"
)

var updateProxyChoices = []choice{
	{"", "直连 GitHub"},
	{"gh-proxy.com", "gh-proxy.com"},
	{"gh-proxy.org", "gh-proxy.org"},
	{"ghfast.top", "ghfast.top"},
	{"custom", "自定义代理"},
}

// Only public GitHub update traffic uses this prefix proxy. Cloud backup clients
// retain their own transport, so their addresses and credentials never enter it.
type updateNetwork struct {
	base  http.RoundTripper
	proxy atomic.Value
}

func newUpdateNetwork() *updateNetwork {
	transport := netproxy.Transport().Clone()
	transport.ResponseHeaderTimeout = 30 * time.Second
	n := &updateNetwork{base: transport}
	n.setProxy("")
	return n
}

func (n *updateNetwork) setProxy(proxy string) { n.proxy.Store(proxy) }

// A prefix is joined with the complete upstream URL, including its query.
// Credentials, query parameters and fragments are not prefix syntax.
func normalizeUpdateProxy(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || strings.Contains(raw, "#") {
		return "", fmt.Errorf("请填写 HTTPS 镜像前缀，不含账号、密码、查询参数或片段")
	}
	return strings.TrimRight(u.String(), "/") + "/", nil
}

func (n *updateNetwork) configure(c Config) {
	proxy := c.UpdateProxy
	if proxy == "custom" {
		proxy = c.CustomUpdateProxy
	} else if proxy != "" {
		proxy = "https://" + proxy + "/"
	}
	n.setProxy(proxy)
}

func (n *updateNetwork) RoundTrip(request *http.Request) (*http.Response, error) {
	proxy, _ := n.proxy.Load().(string)
	if proxy == "" {
		return n.base.RoundTrip(request)
	}
	prefix, err := normalizeUpdateProxy(proxy)
	if err != nil {
		return nil, err
	}
	switch request.URL.Host {
	case "github.com", "api.github.com", "raw.githubusercontent.com", "objects.githubusercontent.com", "release-assets.githubusercontent.com":
	default:
		return n.base.RoundTrip(request)
	}
	if request.URL.Scheme != "https" || request.URL.User != nil || request.Header.Get("Authorization") != "" || request.Header.Get("Cookie") != "" {
		return nil, fmt.Errorf("更新代理只接受不含凭据的 HTTPS 请求")
	}
	forward := request.Clone(request.Context())
	forward.URL, _ = url.Parse(prefix + request.URL.String())
	forward.Host = ""
	return n.base.RoundTrip(forward)
}
