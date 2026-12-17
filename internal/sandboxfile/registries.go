package sandboxfile

import "strings"

// RegistryGroup is one ecosystem's package registry hosts.
type RegistryGroup struct {
	Name  string
	Hosts []string
}

// Registries is the default list behind network.registries (SPEC 7.2): the
// registries of common package managers. In gated mode with registries on,
// these hosts answer downloads only (GET and HEAD), so nothing can be
// published or uploaded through them. Host names use the same form as a
// rule's host: an exact name, or "*." for any subdomain.
var Registries = []RegistryGroup{
	{"Alpine Linux", []string{"*.alpinelinux.org"}},
	{"PyPI", []string{"pypi.org", "files.pythonhosted.org"}},
	{"npm", []string{"registry.npmjs.org", "registry.yarnpkg.com"}},
	{"Rust", []string{"crates.io", "index.crates.io", "static.crates.io"}},
	{"Go", []string{"proxy.golang.org", "sum.golang.org"}},
	{"Java", []string{"repo.maven.apache.org", "repo1.maven.org", "plugins.gradle.org", "plugins-artifacts.gradle.org", "services.gradle.org", "downloads.gradle.org"}},
	{"Ruby", []string{"rubygems.org", "index.rubygems.org"}},
}

// registryNames lists the ecosystems for the acceptance text.
func registryNames() string {
	names := make([]string, len(Registries))
	for i, g := range Registries {
		names[i] = g.Name
	}
	return strings.Join(names, ", ")
}

// registriesWhy is shown to the user before they accept network.registries.
// It carries the warning: download-only is the most the gateway can enforce.
func registriesWhy() string {
	return "the agent can download from common package registries (" + registryNames() + "), downloads only. " +
		"Warning: what it asks those registries for, and when, still reaches them, which can carry information out, " +
		"and a package can bring code or instructions into the sandbox"
}
