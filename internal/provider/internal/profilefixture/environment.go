package profilefixture

// Environment returns a fresh explicit launch snapshot for catalog
// preparations whose provider factory does not depend on its contents.
func Environment() []string {
	return []string{"PATH=/catalog-test-bin", "LANG=C"}
}
