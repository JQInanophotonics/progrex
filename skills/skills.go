// Package skills is the agent skill, for the program to carry.
package skills

import _ "embed"

// Progrex teaches an agent when and how to use progrex.
//
//go:embed progrex/SKILL.md
var Progrex []byte
