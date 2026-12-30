package policies_test

import (
	"testing"

	. "github.com/onsi/gomega"

	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/config/http"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/config/policies"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/config/policies/policiesfakes"
)

func TestCompositePolicyGenerator(t *testing.T) {
	t.Parallel()

	fakeGen1 := &policiesfakes.GeneratorMock{}
	fakeGen2 := &policiesfakes.GeneratorMock{}

	fakeGen1.GenerateForServerFunc = func([]policies.Policy, http.Server) policies.GenerateResultFiles {
		return policies.GenerateResultFiles{
			{Name: "gen1Server", Content: []byte("gen1Server-content")},
		}
	}
	fakeGen1.GenerateForStreamServerFunc = func([]policies.Policy) policies.GenerateResultFiles {
		return policies.GenerateResultFiles{
			{Name: "gen1StreamServer", Content: []byte("gen1StreamServer-content")},
		}
	}
	fakeGen1.GenerateForLocationFunc = func([]policies.Policy, http.Location) policies.GenerateResultFiles {
		return policies.GenerateResultFiles{
			{Name: "gen1Location", Content: []byte("gen1Location-content")},
		}
	}
	fakeGen1.GenerateForInternalLocationFunc = func([]policies.Policy, http.Location) policies.GenerateResultFiles {
		return policies.GenerateResultFiles{
			{Name: "gen1IntLocation", Content: []byte("gen1IntLocation-content")},
		}
	}

	fakeGen2.GenerateForServerFunc = func([]policies.Policy, http.Server) policies.GenerateResultFiles {
		return policies.GenerateResultFiles{
			{Name: "gen2Server", Content: []byte("gen2Server-content")},
		}
	}
	fakeGen2.GenerateForStreamServerFunc = func([]policies.Policy) policies.GenerateResultFiles {
		return policies.GenerateResultFiles{
			{Name: "gen2StreamServer", Content: []byte("gen2StreamServer-content")},
		}
	}
	fakeGen2.GenerateForLocationFunc = func([]policies.Policy, http.Location) policies.GenerateResultFiles {
		return policies.GenerateResultFiles{
			{Name: "gen2Location", Content: []byte("gen2Location-content")},
		}
	}
	fakeGen2.GenerateForInternalLocationFunc = func([]policies.Policy, http.Location) policies.GenerateResultFiles {
		return policies.GenerateResultFiles{
			{Name: "gen2IntLocation", Content: []byte("gen2IntLocation-content")},
		}
	}

	generator := policies.NewCompositeGenerator(fakeGen1, fakeGen2)

	tests := []struct {
		generate func() policies.GenerateResultFiles
		name     string
		expFiles policies.GenerateResultFiles
	}{
		{
			name:     "returns proper server content",
			generate: func() policies.GenerateResultFiles { return generator.GenerateForServer(nil, http.Server{}) },
			expFiles: policies.GenerateResultFiles{
				{Name: "gen1Server", Content: []byte("gen1Server-content")},
				{Name: "gen2Server", Content: []byte("gen2Server-content")},
			},
		},
		{
			name:     "returns proper location content",
			generate: func() policies.GenerateResultFiles { return generator.GenerateForLocation(nil, http.Location{}) },
			expFiles: policies.GenerateResultFiles{
				{Name: "gen1Location", Content: []byte("gen1Location-content")},
				{Name: "gen2Location", Content: []byte("gen2Location-content")},
			},
		},
		{
			name:     "returns proper stream server content",
			generate: func() policies.GenerateResultFiles { return generator.GenerateForStreamServer(nil) },
			expFiles: policies.GenerateResultFiles{
				{Name: "gen1StreamServer", Content: []byte("gen1StreamServer-content")},
				{Name: "gen2StreamServer", Content: []byte("gen2StreamServer-content")},
			},
		},
		{
			name: "returns proper internal location content",
			generate: func() policies.GenerateResultFiles {
				return generator.GenerateForInternalLocation(nil, http.Location{})
			},
			expFiles: policies.GenerateResultFiles{
				{Name: "gen1IntLocation", Content: []byte("gen1IntLocation-content")},
				{Name: "gen2IntLocation", Content: []byte("gen2IntLocation-content")},
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)
			g.Expect(test.generate()).To(BeEquivalentTo(test.expFiles))
		})
	}
}

func TestUnimplementedPolicyGenerator(t *testing.T) {
	t.Parallel()

	generator := policies.UnimplementedGenerator{}

	tests := []struct {
		generate func() policies.GenerateResultFiles
		name     string
	}{
		{
			name:     "GenerateForServer",
			generate: func() policies.GenerateResultFiles { return generator.GenerateForServer(nil, http.Server{}) },
		},
		{
			name:     "GenerateForLocation",
			generate: func() policies.GenerateResultFiles { return generator.GenerateForLocation(nil, http.Location{}) },
		},
		{
			name:     "GenerateForStreamServer",
			generate: func() policies.GenerateResultFiles { return generator.GenerateForStreamServer(nil) },
		},
		{
			name: "GenerateForInternalLocation",
			generate: func() policies.GenerateResultFiles {
				return generator.GenerateForInternalLocation(nil, http.Location{})
			},
		},
	}

	for _, test := range tests {
		t.Run("returns nil for "+test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)
			g.Expect(test.generate()).To(BeNil())
		})
	}
}
