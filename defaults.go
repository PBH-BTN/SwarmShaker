// Package swarmshaker provides the configuration shared by the CLI and the example.
package swarmshaker

import _ "embed"

//go:embed config.example.yml
var DefaultYAML string
