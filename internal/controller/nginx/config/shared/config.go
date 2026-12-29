package shared //nolint:revive,nolintlint // ignoring meaningless package name

import "strings"

// Map defines an NGINX map.
type Map struct {
	Source       string
	Variable     string
	Include      string
	Parameters   []MapParameter
	UseHostnames bool
}

// MapParameter defines a Value and Result pair in a Map.
type MapParameter struct {
	Value  string
	Result string
}

// IPFamily holds the IP family configuration to be used by NGINX.
type IPFamily struct {
	IPv4 bool
	IPv6 bool
}

// RewriteClientIPSettings holds the configuration for the rewrite client IP settings.
type RewriteClientIPSettings struct {
	RealIPHeader  string
	ProxyProtocol string
	RealIPFrom    []string
	Recursive     bool
}

const (
	ProxyProtocolDirective = " proxy_protocol"

	ProxyCacheRootPath        = "/var/cache/nginx"
	proxyCacheZoneNamePrefix  = "nginx_gateway_cache"
	proxyCacheDefaultZoneName = proxyCacheZoneNamePrefix + "_default"
)

// ProxyCacheZoneName returns the name of the proxy cache zone for the given cache levels.
// Changing the levels creates a new, empty cache.
func ProxyCacheZoneName(levels string) string {
	if levels == "" {
		return proxyCacheDefaultZoneName
	}

	return proxyCacheZoneNamePrefix + "_" + strings.ReplaceAll(levels, ":", "_")
}

// ProxyCachePath returns the directory of the proxy cache zone. Each zone has its own directory,
// so a new zone never loads cache files written with different levels.
func ProxyCachePath(zoneName string) string {
	return ProxyCacheRootPath + "/" + zoneName
}

// Include defines a file that's included via the include directive.
type Include struct {
	Name    string
	Content []byte
}
