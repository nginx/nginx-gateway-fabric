package framework

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	. "github.com/onsi/ginkgo/v2"
	core "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
)

// ExpectedNginxField contains an nginx directive key and value,
// and the expected file, server, and location block that it should exist in.
type ExpectedNginxField struct {
	// CaptureValue, when non-nil, is populated with the actual directive value when the field is found.
	// This allows callers to retrieve the matched value without a separate lookup.
	// When CaptureValue is non-nil and Value is "", any directive value matches (wildcard).
	CaptureValue *string
	// Directive is the directive name.
	Directive string
	// Value is the value for the directive. Can be the full value or a substring. If it's a substring,
	// then ValueSubstringAllowed should be true.
	Value string
	// File is the file name that should contain the directive. Can be a full filename or a substring.
	File string
	// Location is the location name that the directive should exist in. The location can be nested in other
	// locations at any depth.
	Location string
	// ParentLocation, when set, requires the Location to be nested at any depth in a location with this name.
	ParentLocation string
	// Server is the server name that the directive should exist in.
	Server string
	// Upstream is the upstream name that the directive should exist in.
	Upstream string
	// Block is the name of a parent block directive (e.g., "oidc_provider") that contains
	// the directive we are looking for. When set, BlockValue must also be set.
	Block string
	// BlockValue is the argument of the parent block directive that identifies which block
	// instance to search within (e.g., the provider name for "oidc_provider").
	BlockValue string
	// AnyServer indicates that the directive can exist in any server block, regardless of server name.
	AnyServer bool
	// ValueSubstringAllowed allows the expected value to be a substring of the real value.
	// This makes it easier for cases when real values are complex file names or contain things we
	// don't care about, and we just want to check if a substring exists.
	ValueSubstringAllowed bool
	// LocationPrefixAllowed allows Location and ParentLocation to be prefixes of the real location names.
	LocationPrefixAllowed bool
}

const crossplaneImageName = "nginx-crossplane:latest"

// ValidateNginxFieldExists accepts the nginx config and the configuration for the expected field,
// and returns whether or not that field exists where it should.
func ValidateNginxFieldExists(conf *Payload, expFieldCfg ExpectedNginxField, opts ...Option) error {
	confJSON, marshalErr := marshalConfig(conf)
	if marshalErr != nil {
		return marshalErr
	}

	if configHasExpectedField(conf, expFieldCfg, opts...) {
		return nil
	}

	directiveErr := fmt.Errorf("directive %s not found in: nginx config %s", expFieldCfg.Directive, confJSON)
	GinkgoWriter.Printf("ERROR: %v\n", directiveErr)

	return directiveErr
}

func marshalConfig(conf *Payload) (string, error) {
	b, err := json.Marshal(conf)
	if err != nil {
		marshalErr := fmt.Errorf("error marshaling nginx config: %w", err)
		GinkgoWriter.Printf("%v\n", marshalErr)

		return "", marshalErr
	}

	return string(b), nil
}

// configHasExpectedField treats the expected file as a substring match because
// crossplane returns absolute generated config paths, while tests usually assert
// against stable file suffixes such as nginx.conf or conf.d include targets.
func configHasExpectedField(conf *Payload, expFieldCfg ExpectedNginxField, opts ...Option) bool {
	for _, config := range conf.Config {
		if !strings.Contains(config.File, expFieldCfg.File) {
			continue
		}

		for _, directive := range config.Parsed {
			if directiveMatches(expFieldCfg, directive, opts...) {
				return true
			}
		}
	}

	return false
}

func directiveMatches(expFieldCfg ExpectedNginxField, directive *Directive, opts ...Option) bool {
	switch {
	case expFieldCfg.Server == "" && expFieldCfg.Upstream == "":
		return matchesDirectiveWithoutServerOrUpstream(expFieldCfg, directive, opts...)
	case expFieldCfg.Server != "":
		return fieldExistsInServer(expFieldCfg, *directive)
	case expFieldCfg.Upstream != "":
		return fieldExistsInUpstream(expFieldCfg, *directive, opts...)
	default:
		return false
	}
}

func matchesDirectiveWithoutServerOrUpstream(
	expFieldCfg ExpectedNginxField,
	directive *Directive,
	opts ...Option,
) bool {
	if expFieldCfg.Block != "" {
		return fieldExistsInBlock(expFieldCfg, *directive, opts...)
	}

	if expFieldCfg.fieldFound(directive, opts...) {
		return true
	}

	if expFieldCfg.Location != "" {
		return fieldExistsInLocation(directive, expFieldCfg) || fieldExistsInServer(expFieldCfg, *directive)
	}

	if expFieldCfg.AnyServer {
		return fieldExistsInServer(expFieldCfg, *directive)
	}

	return false
}

func fieldExistsInServer(
	expFieldCfg ExpectedNginxField,
	directive Directive,
) bool {
	if directive.Directive != "server" {
		return false
	}

	serverName := getServerName(directive.Block)
	matchesUnnamedStreamServer := expFieldCfg.AnyServer && expFieldCfg.Server == "" && expFieldCfg.Location == ""
	if serverName != expFieldCfg.Server && !matchesUnnamedStreamServer {
		return false
	}

	for _, serverDirective := range directive.Block {
		if expFieldCfg.Location == "" && expFieldCfg.fieldFound(serverDirective) {
			return true
		} else if serverDirective.Directive == "location" &&
			fieldExistsInLocation(serverDirective, expFieldCfg) {
			return true
		}
	}

	return false
}

func fieldExistsInUpstream(
	expFieldCfg ExpectedNginxField,
	directive Directive,
	opts ...Option,
) bool {
	options := TestOptions(opts...)
	if options.logEnabled {
		GinkgoWriter.Printf(
			"Checking upstream for directive %q with value %q\n",
			expFieldCfg.Directive,
			expFieldCfg.Value,
		)
	}
	if directive.Directive == "upstream" && directive.Args[0] == expFieldCfg.Upstream {
		for _, directive := range directive.Block {
			if expFieldCfg.fieldFound(directive) {
				return true
			}
		}
	}
	return false
}

// fieldExistsInBlock checks whether the expected directive exists inside a named block directive
// (e.g., inside an "oidc_provider" block whose argument matches BlockValue).
func fieldExistsInBlock(
	expFieldCfg ExpectedNginxField,
	directive Directive,
	opts ...Option,
) bool {
	if directive.Directive == expFieldCfg.Block && strings.Join(directive.Args, " ") == expFieldCfg.BlockValue {
		for _, blockDirective := range directive.Block {
			if expFieldCfg.Location != "" && blockDirective.Directive == "location" {
				if fieldExistsInLocation(blockDirective, expFieldCfg) {
					return true
				}
			} else if expFieldCfg.Location == "" && expFieldCfg.fieldFound(blockDirective, opts...) {
				return true
			}
		}
	}
	return false
}

func getServerName(serverBlock Directives) string {
	for _, directive := range serverBlock {
		if directive.Directive == "server_name" {
			return directive.Args[0]
		}
	}

	return ""
}

func (e ExpectedNginxField) fieldFound(directive *Directive, opts ...Option) bool {
	options := TestOptions(opts...)
	arg := strings.Join(directive.Args, " ")

	valueMatch := arg == e.Value
	if e.CaptureValue != nil && e.Value == "" {
		valueMatch = true
	} else if e.ValueSubstringAllowed {
		valueMatch = strings.Contains(arg, e.Value)
	}

	if directive.Directive == e.Directive && valueMatch {
		if options.logEnabled {
			GinkgoWriter.Printf(
				"Found field %q with value %q in field %q with value %q\n",
				e.Directive,
				e.Value,
				directive.Directive,
				arg,
			)
		}
		if e.CaptureValue != nil {
			*e.CaptureValue = arg
		}
		return true
	}

	return false
}

// fieldExistsInLocation reports whether the expected directive is in locationDirective or a location nested in it.
func fieldExistsInLocation(locationDirective *Directive, expFieldCfg ExpectedNginxField) bool {
	return expFieldCfg.fieldExistsInLocationTree(locationDirective, expFieldCfg.ParentLocation == "")
}

// fieldExistsInLocationTree searches locationDirective and its nested locations; insideParent is true once
// within the ParentLocation (or when none is set).
func (e ExpectedNginxField) fieldExistsInLocationTree(locationDirective *Directive, insideParent bool) bool {
	if len(locationDirective.Args) == 0 {
		return false
	}

	// location could start with '=', so get the last element which is the path
	loc := locationDirective.Args[len(locationDirective.Args)-1]
	if insideParent && e.nameMatches(loc, e.Location) {
		for _, directive := range locationDirective.Block {
			if e.fieldFound(directive) {
				return true
			}
		}
	}

	childInsideParent := insideParent || e.nameMatches(loc, e.ParentLocation)
	for _, directive := range locationDirective.Block {
		if directive.Directive == "location" && e.fieldExistsInLocationTree(directive, childInsideParent) {
			return true
		}
	}

	return false
}

func (e ExpectedNginxField) nameMatches(loc, expected string) bool {
	if e.LocationPrefixAllowed {
		return strings.HasPrefix(loc, expected)
	}

	return loc == expected
}

// injectCrossplaneContainer adds an ephemeral container that contains crossplane for parsing
// nginx config. It attaches to the nginx container and shares volumes with it.
func injectCrossplaneContainer(
	k8sClient kubernetes.Interface,
	timeout time.Duration,
	ngfPodName,
	namespace,
	crossplaneImageRepo string,
) error {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	image := crossplaneImageName
	if crossplaneImageRepo != "" {
		image = crossplaneImageRepo + "/" + image
	}

	pod := &core.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:      ngfPodName,
			Namespace: namespace,
		},
		Spec: core.PodSpec{
			EphemeralContainers: []core.EphemeralContainer{
				{
					TargetContainerName: "nginx",
					EphemeralContainerCommon: core.EphemeralContainerCommon{
						Name:            "crossplane",
						Image:           image,
						ImagePullPolicy: "IfNotPresent",
						Stdin:           true,
						VolumeMounts: []core.VolumeMount{
							{
								MountPath: "/etc/nginx/conf.d",
								Name:      "nginx-conf",
							},
							{
								MountPath: "/etc/nginx/stream-conf.d",
								Name:      "nginx-stream-conf",
							},
							{
								MountPath: "/etc/nginx/main-includes",
								Name:      "nginx-main-includes",
							},
							{
								MountPath: "/etc/nginx/secrets",
								Name:      "nginx-secrets",
							},
							{
								MountPath: "/etc/nginx/includes",
								Name:      "nginx-includes",
							},
						},
					},
				},
			},
		},
	}

	podClient := k8sClient.CoreV1().Pods(namespace)
	if _, err := podClient.UpdateEphemeralContainers(ctx, ngfPodName, pod, metav1.UpdateOptions{}); err != nil {
		containerErr := fmt.Errorf("error adding ephemeral container: %w", err)
		GinkgoWriter.Printf("%v\n", containerErr)

		return containerErr
	}

	return nil
}

// The following types are copied from https://github.com/nginxinc/nginx-go-crossplane,
// with unnecessary fields stripped out.
type Payload struct {
	Config []Config `json:"config"`
}

type Config struct {
	File   string     `json:"file"`
	Parsed Directives `json:"parsed"`
}

type Directive struct {
	Comment   *string    `json:"comment,omitempty"`
	Directive string     `json:"directive"`
	File      string     `json:"file,omitempty"`
	Args      []string   `json:"args"`
	Includes  []int      `json:"includes,omitempty"`
	Block     Directives `json:"block,omitempty"`
	Line      int        `json:"line"`
}

type Directives []*Directive
