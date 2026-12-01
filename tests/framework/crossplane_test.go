package framework

import (
	"testing"

	. "github.com/onsi/gomega"
)

func testNginxConfig() *Payload {
	return &Payload{
		Config: []Config{
			{
				File: "/etc/nginx/conf.d/http.conf",
				Parsed: Directives{
					{
						Directive: "server",
						Block: Directives{
							{Directive: "server_name", Args: []string{"cafe.example.com"}},
							{
								Directive: "location",
								Args:      []string{"/coffee"},
								Block: Directives{
									{Directive: "proxy_pass", Args: []string{"http://coffee"}},
								},
							},
							{
								Directive: "location",
								Args:      []string{"/tea/"},
								Block: Directives{
									{
										Directive: "location",
										Args:      []string{"$ngf_match_0_1_0"},
										Block: Directives{
											{Directive: "include", Args: []string{"/etc/nginx/includes/tea.conf"}},
										},
									},
									{Directive: "return", Args: []string{"404"}},
								},
							},
							{
								Directive: "location",
								Args:      []string{"=", "/soda"},
								Block: Directives{
									{Directive: "include", Args: []string{"/etc/nginx/includes/hop.conf"}},
								},
							},
							{
								Directive: "location",
								Args:      []string{"^~", "/_ngf-internal-exact-0-2"},
								Block: Directives{
									{
										Directive: "location",
										Args:      []string{"$ngf_match_0_2_0"},
										Block: Directives{
											{Directive: "include", Args: []string{"/etc/nginx/includes/soda.conf"}},
										},
									},
								},
							},
						},
					},
				},
			},
		},
	}
}

func TestValidateNginxFieldExistsInLocations(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		field    ExpectedNginxField
		expFound bool
	}{
		{
			name: "top-level location",
			field: ExpectedNginxField{
				Directive: "proxy_pass",
				Value:     "http://coffee",
				File:      "http.conf",
				Server:    "cafe.example.com",
				Location:  "/coffee",
			},
			expFound: true,
		},
		{
			name: "exact top-level location",
			field: ExpectedNginxField{
				Directive: "include",
				Value:     "/etc/nginx/includes/hop.conf",
				File:      "http.conf",
				Server:    "cafe.example.com",
				Location:  "/soda",
			},
			expFound: true,
		},
		{
			name: "nested location",
			field: ExpectedNginxField{
				Directive: "include",
				Value:     "/etc/nginx/includes/tea.conf",
				File:      "http.conf",
				Server:    "cafe.example.com",
				Location:  "$ngf_match_0_1_0",
			},
			expFound: true,
		},
		{
			name: "nested location by prefix within its parent",
			field: ExpectedNginxField{
				Directive:             "include",
				Value:                 "/etc/nginx/includes/tea.conf",
				File:                  "http.conf",
				Server:                "cafe.example.com",
				Location:              "$ngf_match_",
				LocationPrefixAllowed: true,
				ParentLocation:        "/tea/",
			},
			expFound: true,
		},
		{
			name: "nested location by prefix within an internal holder parent matched by prefix",
			field: ExpectedNginxField{
				Directive:             "include",
				Value:                 "/etc/nginx/includes/soda.conf",
				File:                  "http.conf",
				Server:                "cafe.example.com",
				Location:              "$ngf_match_",
				LocationPrefixAllowed: true,
				ParentLocation:        "/_ngf-internal-exact-",
			},
			expFound: true,
		},
		{
			name: "nested location in a different parent",
			field: ExpectedNginxField{
				Directive:             "include",
				Value:                 "/etc/nginx/includes/tea.conf",
				File:                  "http.conf",
				Server:                "cafe.example.com",
				Location:              "$ngf_match_",
				LocationPrefixAllowed: true,
				ParentLocation:        "/coffee",
			},
			expFound: false,
		},
		{
			name: "prefix is not allowed by default",
			field: ExpectedNginxField{
				Directive: "include",
				Value:     "/etc/nginx/includes/tea.conf",
				File:      "http.conf",
				Server:    "cafe.example.com",
				Location:  "$ngf_match_",
			},
			expFound: false,
		},
		{
			name: "directive of the nested location is not in the parent",
			field: ExpectedNginxField{
				Directive: "include",
				Value:     "/etc/nginx/includes/tea.conf",
				File:      "http.conf",
				Server:    "cafe.example.com",
				Location:  "/tea/",
			},
			expFound: false,
		},
		{
			name: "location without server",
			field: ExpectedNginxField{
				Directive: "include",
				Value:     "/etc/nginx/includes/soda.conf",
				File:      "http.conf",
				Location:  "$ngf_match_0_2_0",
			},
			expFound: false,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			g.Expect(configHasExpectedField(testNginxConfig(), test.field)).To(Equal(test.expFound))
		})
	}
}
