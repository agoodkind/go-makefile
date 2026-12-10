package docstructure

// Short returns one. // want `doc_structure: add an introduction`
func Short() int { return 1 }

// Heading returns one. // want `doc_structure: add an introduction`
//
// The result is one.
//
// # Examples
func Heading() int { return 1 }

// Complete returns one.
//
// The result is always one.
//
// Example:
//
//	Complete() == 1
func Complete() int { return 1 }

// List returns one.
//
// The result is always one.
//
// Examples:
//   - Result: The call returns 1.
func List() int { return 1 }

type cache struct{}

// Signature returns a cached entry. // want `doc_structure: show an example result`
//
// A missing entry returns an empty string.
//
// Example:
//
//	func (value cache) Signature(key string) string
func (cache) Signature(string) string { return "" }

// Placeholder returns a cached entry. // want `doc_structure: show an example result`
//
// A missing entry returns an empty string.
//
// Example:
//
//	c.Placeholder(key)
func (cache) Placeholder(string) string { return "" }

// Bare returns a cached entry. // want `doc_structure: show an example result`
//
// A missing entry returns an empty string.
//
// Example:
//
//	c.Bare("missing")
func (cache) Bare(string) string { return "" }

// URL returns a cached entry. // want `doc_structure: show an example result`
//
// A missing entry returns an empty string.
//
// Example:
//
//	c.URL("https://result:443")
func (cache) URL(string) string { return "" }

// Discarded returns a cached entry. // want `doc_structure: show an example result`
//
// A missing entry returns an empty string.
//
// Example:
//
//	_ = c.Discarded("missing")
func (cache) Discarded(string) string { return "" }

// Unused returns a cached entry. // want `doc_structure: show an example result`
//
// A missing entry returns an empty string.
//
// Example:
//
//	entry := c.Unused("missing")
//	println("unrelated")
func (cache) Unused(string) string { return "" }

// BareList returns a cached entry. // want `doc_structure: show an example result`
//
// A missing entry returns an empty string.
//
// Examples:
//   - c.BareList("missing")
func (cache) BareList(string) string { return "" }

// Lookup returns a cached entry and reports whether the key exists.
//
// A missing entry returns an empty string and false.
//
// Example:
//
//	_, found := c.Lookup("missing")
//	println(found) // false
func (cache) Lookup(string) (string, bool) { return "", false }

// Reset clears the cache.
//
// All keys become unavailable after a reset.
//
// Example:
//
//	c.Reset()
//	// Effect:
//	// A lookup for a previously cached key reports false.
func (cache) Reset() {}

// Layout returns a record.
//
// Each record includes the key.
//
// A record has this JSON layout:
//
//	{"key": "blue"}
func Layout() string { return `{"key":"blue"}` }

// private returns one.
func private() int { return 1 }

func Missing() int { return 1 }
