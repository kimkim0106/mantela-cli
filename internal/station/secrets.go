package station

// ExtensionSecret returns the name of the secret template for an extension.
func ExtensionSecret(number string) string { return "secret-" + number }

// TrunkSecret returns the name of the secret template for a trunk.
func TrunkSecret(slug string) string { return "secret-trunk-" + slug }

// GeneratesTrunk reports whether the pjsip config and outbound route are generated for p.
func (p *Provider) GeneratesTrunk() bool {
	return p.Enabled && p.Trunk != nil
}

// RequiredSecrets returns the secret templates the generated pjsip.conf inherits from,
// in the order used.
func (st *Station) RequiredSecrets() []string {
	var names []string
	for _, e := range st.Extensions {
		names = append(names, ExtensionSecret(e.Number))
	}
	for _, p := range st.Providers {
		if p.GeneratesTrunk() {
			names = append(names, TrunkSecret(p.Slug))
		}
	}
	return names
}
