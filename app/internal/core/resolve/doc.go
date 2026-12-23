// Package resolve turns a project's namespace files into environment variables.
// It is the only implementation of envx's resolution rules: every command that
// reads, checks, delivers, or packs variables goes through it, so none of them
// can disagree about a variable's value.
//
// # Stages
//
// Resolution is a sequence of stages, and a caller stops at the one it needs:
//
//  1. Definitions ([Pipeline.Open]): the project's namespace files are parsed
//     and merged in include order, a later definition replacing an earlier one
//     as a whole. A key conflict configured as an error fails here unless the
//     caller reports conflicts itself. No environment is selected and the host
//     is not read. Packing stops here.
//  2. Declared ([Definitions.Declare]): one environment is selected, and each
//     host value is matched by exported name and chosen or shadowed. Nothing is
//     decrypted. Comparing environments stops here.
//  3. Resolved ([Declared.Resolve]): values are evaluated on demand, so reading
//     one variable touches only what it depends on.
//
// # Evaluation
//
// One evaluator produces every value, finding, and error. For each variable it:
//
//  1. takes a winning host value literally, or else reads the YAML text as a
//     template;
//  2. substitutes each ${scheme://path} with the secret it decrypts or fetches,
//     and each ${NAME} with that variable's evaluated value. A secret reference
//     that is the whole value needs no ${} when its provider is declared.
//     Substituted text is literal: a template inside it is never expanded;
//  3. checks the final value against the variable's schema.
//
// Masked, it decrypts nothing and treats secrets and host values as unknown,
// checking only values composed entirely of YAML text. Revealed, a variable is
// usable only if everything it depends on is.
//
// References can only appear in YAML text, so the reference graph is known
// before anything is decrypted. Cycles are found on that graph, which makes a
// variable's result independent of the order variables are evaluated in.
//
// Variables are named three ways. The YAML key is written in the file, the name
// is its normalized form that references use, and the exported key adds the
// prefix and suffix. Errors lead with the YAML key and its file and line.
package resolve
