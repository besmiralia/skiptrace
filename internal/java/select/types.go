// Package javaselect turns one traced Maven or Gradle test run into a per-test
// selection. Dependencies are source files and resources opened during a test,
// not class-file checksums, so a change is visible before the next compile.
//
// The directory is internal/java/select. The package cannot be named select
// because select is a Go keyword.
//
// A private or static method change selects a test only when a class that test
// opened names the method in its constant pool. Any other method, field,
// initializer, annotation, superclass, or interface change selects every test
// that opened the class. Reflection selects those tests too: a constant pool
// that mentions java/lang/reflect/Method, Class.forName, getDeclaredMethod,
// getMethod, MethodHandles, or an invokedynamic whose name does not resolve.
//
// When a window, a class file, or a source parse is ambiguous, Slice reports
// fail-closed and the caller runs every test.
package javaselect

// TestID is one test method. Class is the fully qualified class name.
type TestID struct {
	Class  string
	Method string
}

// MethodRef is a method mentioned from a constant pool. Owner is the JVM
// internal name (com/foo/Bar).
type MethodRef struct {
	Owner string
	Name  string
	Desc  string
}

// Deps is what one test opened, plus the method facts needed to select it later.
//
// Digests and Shape are captured by AttachSources. Digests maps a repo-relative
// path to the sha256 hex of the file bytes. Shape maps a Java path to the sha256
// hex of those bytes with method spans blanked, so Decide can tell a method-body
// edit from a field, signature-adjacent, or other structural edit. Slice leaves
// both nil.
type Deps struct {
	Sources       []string          // repo-relative, slash-separated
	Methods       []MethodRef       // constant-pool refs from project classes opened in the window
	Reflective    bool              // an opened class uses reflection or an unresolved invokedynamic
	MethodFlags   map[string]uint16 // "com.foo.Bar.methodName" -> access flags
	SourceMethods map[string]string // "com.foo.Bar.methodName" -> sha256 hex of the source method
	Unparsed      bool              // a Java dependency could not be parsed; Decide fails closed for it
	Digests       map[string]string // repo-relative path -> sha256 hex at record time
	Shape         map[string]string // Java path -> sha256 hex with method spans blanked
}

// Decision is which tests to run. All means the original command: Tests is empty.
// A false All with an empty Tests means nothing changed and the caller skips
// the command. Otherwise Tests is the subset to run.
type Decision struct {
	All   bool
	Tests []TestID
}
