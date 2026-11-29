//go:build !select_request_types || request_type_http

package requesttypes

// The http request type is internal/fetch's own, the type its pipeline is
// built around: internal/fetch/requesttype_http.go registers it, under this
// same constraint, which a test of internal/fetch holds the two to. This
// file names it here with the other types, so that the build tools and the
// tests find every type of the tree in one place.
