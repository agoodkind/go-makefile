//go:build !darwin

// Package dirhide applies platform-native hidden attributes to generated build
// directories without failing builds when flags cannot be changed.
package dirhide

// Hide leaves Unix dot-directories unchanged outside macOS because a leading
// dot already hides them.
//
// Hide is a no-op on platforms without BSD hidden flags.
//
// Example:
//
//	".make" (hidden by leading dot, flags unchanged)
func Hide(_ string) {}
