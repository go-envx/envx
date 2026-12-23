// Package syntax tokenizes values into literal text and references, each naming
// a variable (${NAME}) or a secret (${scheme://path}, or scheme://path as a whole
// value), and substitutes them using a lookup function.
package syntax
