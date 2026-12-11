package main

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/util/validation"

	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/provisioner"
)

const (
	// Regex from: https://github.com/kubernetes-sigs/gateway-api/blob/v1.4.1/apis/v1/shared_types.go#L675
	controllerNameRegex = `^[a-z0-9]([-a-z0-9]*[a-z0-9])?(\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)*\/[A-Za-z0-9\/\-._~%!$&'()*+,;=:]+$` //nolint:lll
)

func validateGatewayControllerName(value string) error {
	if len(value) == 0 {
		return errors.New("must be set")
	}

	fields := strings.Split(value, "/")
	l := len(fields)
	if l < 2 {
		return errors.New("invalid format; must be DOMAIN/PATH")
	}

	if fields[0] != domain {
		return fmt.Errorf("invalid domain: %s; domain must be: %s", fields[0], domain)
	}

	re := regexp.MustCompile(controllerNameRegex)
	if !re.MatchString(value) {
		return fmt.Errorf("invalid gateway controller name: %s; expected format is DOMAIN/PATH", value)
	}

	return nil
}

// validatePlusSecretName validates a Plus Secret name, rejecting the reserved suffix
// provisioner.NginxMgmtBootstrapSecretNameSuffix to prevent suffix collision in assignNamedSecret.
func validatePlusSecretName(value string) error {
	if err := validateResourceName(value); err != nil {
		return err
	}
	if strings.HasSuffix(value, provisioner.NginxMgmtBootstrapSecretNameSuffix) {
		return fmt.Errorf("name ending in %q is reserved for internal use", provisioner.NginxMgmtBootstrapSecretNameSuffix)
	}
	return nil
}

func validateResourceName(value string) error {
	if len(value) == 0 {
		return errors.New("must be set")
	}

	// used by Kubernetes to validate resource names
	messages := validation.IsDNS1123Subdomain(value)
	if len(messages) > 0 {
		msg := strings.Join(messages, "; ")
		return fmt.Errorf("invalid format: %s", msg)
	}

	return nil
}

// validateNamespacedResourceName validates a resource name that may optionally be prefixed with a namespace
// in the format "namespace/name". Both the namespace and name portions must be valid DNS1123 subdomains.
// If no "/" is present, the entire value is validated as a plain resource name.
func validateNamespacedResourceName(value string) error {
	if len(value) == 0 {
		return errors.New("must be set")
	}

	parts := strings.Split(value, "/")
	switch len(parts) {
	case 1:
		return validateResourceName(value)
	case 2:
		if msgs := validation.IsDNS1123Subdomain(parts[0]); len(msgs) > 0 {
			return fmt.Errorf("invalid namespace: %s", strings.Join(msgs, "; "))
		}
		if msgs := validation.IsDNS1123Subdomain(parts[1]); len(msgs) > 0 {
			return fmt.Errorf("invalid name: %s", strings.Join(msgs, "; "))
		}
		return nil
	default:
		return fmt.Errorf("invalid format: expected name or namespace/name, got %q", value)
	}
}

// validateClusterDomain validates the Kubernetes cluster DNS domain (e.g. "cluster.local"). The value
// is interpolated verbatim into in-cluster Service URLs and certificate DNS SANs, so it must be a valid
// DNS-1123 subdomain (lowercase alphanumerics, '-' and '.'); qualified names such as "my/domain" or
// values with uppercase characters would produce malformed DNS names and are rejected.
func validateClusterDomain(name string) error {
	if len(name) == 0 {
		return errors.New("must be set")
	}

	messages := validation.IsDNS1123Subdomain(name)
	if len(messages) > 0 {
		msg := strings.Join(messages, "; ")
		return fmt.Errorf("invalid format: %s", msg)
	}

	return nil
}

func validateIP(ip string) error {
	if ip == "" {
		return errors.New("IP address must be set")
	}
	if net.ParseIP(ip) == nil {
		return fmt.Errorf("%q must be a valid IP address", ip)
	}

	return nil
}

// validateEndpoint validates an endpoint, which is <host>:<port> where host is either a hostname or an IP address.
func validateEndpoint(endpoint string) error {
	host, port, err := net.SplitHostPort(endpoint)
	if err != nil {
		return fmt.Errorf("%q must be in the format <host>:<port>: %w", endpoint, err)
	}

	if err := validatePortString(port); err != nil {
		return err
	}

	if err := validateIP(host); err == nil {
		return nil
	}

	if errs := validation.IsDNS1123Subdomain(host); len(errs) == 0 {
		return nil
	}

	// we don't know if the user intended to use a hostname or an IP address,
	// so we return a generic error message
	return fmt.Errorf("%q must be in the format <host>:<port>", endpoint)
}

func validateEndpointOptionalPort(value string) error {
	if len(value) == 0 {
		return errors.New("must be set")
	}

	host, port, err := splitHostPort(value)
	if err != nil {
		return err
	}

	if port != "" {
		if err := validatePortString(port); err != nil {
			return err
		}
	}

	if err := validateIP(host); err == nil {
		return nil
	}

	if errs := validation.IsDNS1123Subdomain(host); len(errs) == 0 {
		return nil
	}

	// we don't know if the user intended to use a hostname or an IP address,
	// so we return a generic error message
	return fmt.Errorf("%q must be in the format [http://|https://]<host>[:<port>]", value)
}

// splitHostPort extracts the host and optional port from an endpoint value that may include an http/https scheme.
// It uses net/url for scheme-prefixed values to correctly handle bracketed IPv6 addresses.
func splitHostPort(value string) (host, port string, err error) {
	if strings.Contains(value, "://") {
		u, parseErr := url.Parse(value)
		if parseErr != nil {
			return "", "", fmt.Errorf("invalid URL %q: %w", value, parseErr)
		}
		if u.Scheme != "http" && u.Scheme != "https" {
			return "", "", fmt.Errorf("unsupported scheme %q: must be http or https", u.Scheme)
		}
		if u.Path != "" && u.Path != "/" {
			return "", "", fmt.Errorf("invalid URL %q: path is not allowed", value)
		}
		if u.RawQuery != "" {
			return "", "", fmt.Errorf("invalid URL %q: query is not allowed", value)
		}
		if u.Fragment != "" {
			return "", "", fmt.Errorf("invalid URL %q: fragment is not allowed", value)
		}
		return u.Hostname(), u.Port(), nil
	}

	// net.SplitHostPort requires a port; when the value has no port, it returns a "missing port" error.
	// We treat that as valid (port is optional) and return the original value as host.
	host, port, splitErr := net.SplitHostPort(value)
	if splitErr != nil {
		if strings.Contains(splitErr.Error(), "missing port") || strings.Contains(splitErr.Error(), "too many colons") {
			return value, "", nil
		}
		return "", "", fmt.Errorf("error splitting %q into host and port: %w", value, splitErr)
	}

	return host, port, nil
}

func validatePortString(port string) error {
	portVal, err := strconv.Atoi(port)
	if err != nil {
		return fmt.Errorf("port must be a valid number: %w", err)
	}
	if errs := validation.IsValidPortNum(portVal); len(errs) != 0 {
		return fmt.Errorf("port outside of valid port range [1 - 65535]: %v", port)
	}
	return nil
}

func validateURL(value string) error {
	if len(value) == 0 {
		return errors.New("must be set")
	}

	parsedURL, err := url.ParseRequestURI(value)
	if err != nil {
		return fmt.Errorf("invalid URL: %w", err)
	}

	if parsedURL.Scheme != "http" && parsedURL.Scheme != "https" {
		return fmt.Errorf("unsupported URL scheme %q: must be http or https", parsedURL.Scheme)
	}

	if parsedURL.Host == "" {
		return errors.New("URL host must be set")
	}

	return nil
}

// validateLabelSelector ensures that a given string is a valid Kubernetes label selector.
func validateLabelSelector(value string) error {
	if value == "" {
		return errors.New("must be set")
	}
	if _, err := labels.Parse(value); err != nil {
		return fmt.Errorf("invalid label selector: %w", err)
	}
	return nil
}

func validatePort(port int) error {
	if port < 1024 || port > 65535 {
		return fmt.Errorf("port outside of valid port range [1024 - 65535]: %v", port)
	}
	return nil
}

// validateAnyPort makes sure a given port is inside the valid range for all ports.
// This includes protected ports (1-1023) and unprivileged ports (1024-65535).
func validateAnyPort(port int) error {
	if port < 1 || port > 65535 {
		return fmt.Errorf("port outside of valid port range [1 - 65535]: %v", port)
	}
	return nil
}

// ensureNoPortCollisions checks if the same port has been defined multiple times.
func ensureNoPortCollisions(ports ...int) error {
	seen := make(map[int]struct{})

	for _, port := range ports {
		if _, ok := seen[port]; ok {
			return fmt.Errorf("port %d has been defined multiple times", port)
		}
		seen[port] = struct{}{}
	}

	return nil
}

// validateCopyArgs ensures that arguments to the initialize command are set.
func validateCopyArgs(srcFiles []string, destDirs []string, permissions []string) error {
	if len(srcFiles) != len(destDirs) {
		return errors.New("source and destination must have the same number of elements")
	}
	if len(srcFiles) != len(permissions) {
		return errors.New("source and permissions must have the same number of elements")
	}
	if len(srcFiles) == 0 {
		return errors.New("source must not be empty")
	}
	if len(destDirs) == 0 {
		return errors.New("destination must not be empty")
	}

	return nil
}
