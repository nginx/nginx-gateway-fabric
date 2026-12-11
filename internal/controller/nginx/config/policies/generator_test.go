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
	fakeGen1.GenerateForInternalLocationFunc = func([]policies.Policy) policies.GenerateResultFiles {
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
	fakeGen2.GenerateForInternalLocationFunc = func([]policies.Policy) policies.GenerateResultFiles {
		return policies.GenerateResultFiles{
			{Name: "gen2IntLocation", Content: []byte("gen2IntLocation-content")},
		}
	}

	generator := policies.NewCompositeGenerator(fakeGen1, fakeGen2)

	t.Run("returns proper server content", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)
		expFiles := policies.GenerateResultFiles{
			{Name: "gen1Server", Content: []byte("gen1Server-content")},
			{Name: "gen2Server", Content: []byte("gen2Server-content")},
		}

		g.Expect(generator.GenerateForServer(nil, http.Server{})).To(BeEquivalentTo(expFiles))
	})

	t.Run("returns proper location content", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)
		expFiles := policies.GenerateResultFiles{
			{Name: "gen1Location", Content: []byte("gen1Location-content")},
			{Name: "gen2Location", Content: []byte("gen2Location-content")},
		}

		g.Expect(generator.GenerateForLocation(nil, http.Location{})).To(BeEquivalentTo(expFiles))
	})

	t.Run("returns proper stream server content", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)
		expFiles := policies.GenerateResultFiles{
			{Name: "gen1StreamServer", Content: []byte("gen1StreamServer-content")},
			{Name: "gen2StreamServer", Content: []byte("gen2StreamServer-content")},
		}

		g.Expect(generator.GenerateForStreamServer(nil)).To(BeEquivalentTo(expFiles))
	})

	t.Run("returns proper internal location content", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)
		expFiles := policies.GenerateResultFiles{
			{Name: "gen1IntLocation", Content: []byte("gen1IntLocation-content")},
			{Name: "gen2IntLocation", Content: []byte("gen2IntLocation-content")},
		}

		g.Expect(generator.GenerateForInternalLocation(nil)).To(BeEquivalentTo(expFiles))
	})
}

func TestUnimplementedPolicyGenerator(t *testing.T) {
	t.Parallel()

	generator := policies.UnimplementedGenerator{}

	t.Run("returns nil for GenerateForServer", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)
		g.Expect(generator.GenerateForServer(nil, http.Server{})).To(BeNil())
	})

	t.Run("returns nil for GenerateForLocation", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)
		g.Expect(generator.GenerateForLocation(nil, http.Location{})).To(BeNil())
	})

	t.Run("returns nil for GenerateForStreamServer", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)
		g.Expect(generator.GenerateForStreamServer(nil)).To(BeNil())
	})

	t.Run("returns nil for GenerateForInternalLocation", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)
		g.Expect(generator.GenerateForInternalLocation(nil)).To(BeNil())
	})
}
