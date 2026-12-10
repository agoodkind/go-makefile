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

type entry struct{ Key string }

// IgnoredField returns a cache entry. // want `doc_structure: show an example result`
//
// A missing entry has an empty key.
//
// Example:
//
//	selected := c.IgnoredField("missing")
//	_ = selected.Key
func (cache) IgnoredField(string) entry { return entry{} }

// UnusedField returns a cache entry. // want `doc_structure: show an example result`
//
// A missing entry has an empty key.
//
// Example:
//
//	key := c.UnusedField("missing").Key
func (cache) UnusedField(string) entry { return entry{} }

// UnrelatedValue returns a cache entry. // want `doc_structure: show an example result`
//
// A missing entry has an empty key.
//
// Example:
//
//	selected, count := c.UnrelatedValue("missing"), 1
//	println(count)
func (cache) UnrelatedValue(string) entry { return entry{} }

// UnusedLength returns a cache entry. // want `doc_structure: show an example result`
//
// A missing entry has an empty key.
//
// Example:
//
//	_ = len(c.UnusedLength("missing").Key)
func (cache) UnusedLength(string) entry { return entry{} }

// PrintedField returns a cache entry.
//
// A missing entry has an empty key.
//
// Example:
//
//	key := c.PrintedField("missing").Key
//	println(len(key)) // 0
func (cache) PrintedField(string) entry { return entry{} }

// ParameterList returns a cache entry. // want `doc_structure: show an example result`
//
// A missing entry has an empty key.
//
// Parameters:
//   - key: the key to look up.
//   - fallback: the entry to return if the key does not exist.
func (cache) ParameterList(key string, fallback entry) entry { return fallback }

// PlaceholderOutput returns a cache entry. // want `doc_structure: show an example result`
//
// A missing entry has an empty key.
//
// Example:
//
//	c.PlaceholderOutput("missing")
//	// Output: ...
//	// Result: TODO
func (cache) PlaceholderOutput(string) entry { return entry{} }

// PlaceholderText returns a cache entry. // want `doc_structure: show an example result`
//
// A missing entry has an empty key.
//
// Example:
//
//	TODO: Add an example.
func (cache) PlaceholderText(string) entry { return entry{} }

// EmptyOutput returns a cache entry. // want `doc_structure: show an example result`
//
// A missing entry has an empty key.
//
// Example:
//
//	Output:
//	...
//	Result:
func (cache) EmptyOutput(string) entry { return entry{} }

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
