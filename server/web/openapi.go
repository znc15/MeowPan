package web

import _ "embed"

//go:embed openapi.yaml
var embeddedOpenAPI []byte

// OpenAPISpec returns the compiled-in OpenAPI 3.1 YAML bytes (empty if stub).
func OpenAPISpec() []byte {
	return embeddedOpenAPI
}
