// Package requesttypes adds the request types a build has to the registry
// of internal/fetch. A request type that is a package of its own,
// internal/fetch/<type>, registers itself when it is imported, and this
// package imports each, one file a type, under the build constraint that
// decides whether a build has it: the one place the type's tag is written.
// internal/config imports this package, so every program and test that
// reads a configuration knows the types its build has.
package requesttypes
