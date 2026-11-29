package descriptor

import (
	"fmt"
	"strings"

	"go.yaml.in/yaml/v3"
)

// Placeholders stand in a generated file for the values "repository init" could not
// find (SPEC-003). A descriptor still holding one is refused.
var Placeholders = []string{
	"<package name>", "<maintainer name>", "<maintainer email>", "<upstream repository>",
	"<upstream tag>", "<linux asset>", "<windows asset>", "<upstream architecture>",
	"<checksums file>", "<description>", "<vendor>", "<homepage>", "<license>",
	"<executable path>", "<license path>", "<autopackager commit SHA>",
	"<index address>", "<version pattern>", "<linux address>", "<windows address>",
	"<checksums address>", "<signature address>", "<key file>",
}

// unfilled returns an error naming the first placeholder found in a value or key.
func unfilled(n *yaml.Node) error {
	if n.Kind == yaml.ScalarNode {
		for _, p := range Placeholders {
			if strings.Contains(n.Value, p) {
				return fmt.Errorf("line %d: placeholder %s must be filled in", n.Line, p)
			}
		}
	}
	for _, c := range n.Content { // aliases are not followed
		if err := unfilled(c); err != nil {
			return err
		}
	}
	return nil
}
