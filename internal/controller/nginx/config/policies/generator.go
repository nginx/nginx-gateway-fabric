package policies

import (
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/config/http"
)

// Generator defines an interface for a policy to implement its appropriate generator functions.
//
//go:generate go tool moq -skip-ensure -pkg policiesfakes -out policiesfakes/fake_generator.go . Generator

type Generator interface {
	// GenerateForMain generates policy configuration for the main block.
	GenerateForMain(policies []Policy) GenerateResultFiles
	// GenerateForHTTP generates policy configuration for the http block.
	GenerateForHTTP(policies []Policy) GenerateResultFiles
	// GenerateForStream generates policy configuration for the stream block.
	GenerateForStream(policies []Policy) GenerateResultFiles
	// GenerateForServer generates policy configuration for the server block.
	GenerateForServer(policies []Policy, server http.Server) GenerateResultFiles
	// GenerateForStreamServer generates policy configuration for the stream server block.
	GenerateForStreamServer(policies []Policy) GenerateResultFiles
	// GenerateForLocation generates policy configuration for a normal location block.
	GenerateForLocation(policies []Policy, location http.Location) GenerateResultFiles
	// GenerateForInternalLocation generates policy configuration for an internal location block.
	GenerateForInternalLocation(policies []Policy, location http.Location) GenerateResultFiles
}

// GenerateResultFiles is a list of files generated for inclusion by policy generators.
type GenerateResultFiles []File

// File is the contents of the generated file.
type File struct {
	Name    string
	Content []byte
}

// CompositeGenerator contains all policy generators.
type CompositeGenerator struct {
	generators []Generator
}

// NewCompositeGenerator returns a new instance of a CompositeGenerator.
func NewCompositeGenerator(generators ...Generator) *CompositeGenerator {
	return &CompositeGenerator{generators: generators}
}

// GenerateForMain calls all policy generators for the main block.
func (g *CompositeGenerator) GenerateForMain(policies []Policy) GenerateResultFiles {
	var compositeResult GenerateResultFiles

	for _, generator := range g.generators {
		compositeResult = append(compositeResult, generator.GenerateForMain(policies)...)
	}

	return compositeResult
}

// GenerateForHTTP calls all policy generators for the http block.
func (g *CompositeGenerator) GenerateForHTTP(policies []Policy) GenerateResultFiles {
	var compositeResult GenerateResultFiles

	for _, generator := range g.generators {
		compositeResult = append(compositeResult, generator.GenerateForHTTP(policies)...)
	}

	return compositeResult
}

// GenerateForStream calls all policy generators for the stream block.
func (g *CompositeGenerator) GenerateForStream(policies []Policy) GenerateResultFiles {
	var compositeResult GenerateResultFiles

	for _, generator := range g.generators {
		compositeResult = append(compositeResult, generator.GenerateForStream(policies)...)
	}

	return compositeResult
}

// GenerateForServer calls all policy generators for the server block.
func (g *CompositeGenerator) GenerateForServer(policies []Policy, server http.Server) GenerateResultFiles {
	var compositeResult GenerateResultFiles

	for _, generator := range g.generators {
		compositeResult = append(compositeResult, generator.GenerateForServer(policies, server)...)
	}

	return compositeResult
}

// GenerateForStreamServer calls all policy generators for the stream server block.
func (g *CompositeGenerator) GenerateForStreamServer(policies []Policy) GenerateResultFiles {
	var compositeResult GenerateResultFiles

	for _, generator := range g.generators {
		compositeResult = append(compositeResult, generator.GenerateForStreamServer(policies)...)
	}

	return compositeResult
}

// GenerateForLocation calls all policy generators for a normal location block.
func (g *CompositeGenerator) GenerateForLocation(policies []Policy, location http.Location) GenerateResultFiles {
	var compositeResult GenerateResultFiles

	for _, generator := range g.generators {
		compositeResult = append(compositeResult, generator.GenerateForLocation(policies, location)...)
	}

	return compositeResult
}

// GenerateForInternalLocation calls all policy generators for an internal location block.
func (g *CompositeGenerator) GenerateForInternalLocation(
	policies []Policy,
	location http.Location,
) GenerateResultFiles {
	var compositeResult GenerateResultFiles

	for _, generator := range g.generators {
		compositeResult = append(compositeResult, generator.GenerateForInternalLocation(policies, location)...)
	}

	return compositeResult
}

// UnimplementedGenerator can be inherited by any policy generator that may not need to implement all of
// possible generations, in order to satisfy the Generator interface.
type UnimplementedGenerator struct{}

func (u UnimplementedGenerator) GenerateForMain(_ []Policy) GenerateResultFiles {
	return nil
}

func (u UnimplementedGenerator) GenerateForHTTP(_ []Policy) GenerateResultFiles {
	return nil
}

func (u UnimplementedGenerator) GenerateForStream(_ []Policy) GenerateResultFiles {
	return nil
}

func (u UnimplementedGenerator) GenerateForServer(_ []Policy, _ http.Server) GenerateResultFiles {
	return nil
}

func (u UnimplementedGenerator) GenerateForStreamServer(_ []Policy) GenerateResultFiles {
	return nil
}

func (u UnimplementedGenerator) GenerateForLocation(_ []Policy, _ http.Location) GenerateResultFiles {
	return nil
}

func (u UnimplementedGenerator) GenerateForInternalLocation(_ []Policy, _ http.Location) GenerateResultFiles {
	return nil
}
