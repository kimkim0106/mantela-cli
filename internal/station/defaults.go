package station

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/BurntSushi/toml"
)

// defaults is the content of defaults.toml. All fields are empty if there is no such file.
//
// [pjsip.*] is kept apart from the other keys, because it is merged key by key in the order
// written. extension.Pjsip and provider.Pjsip are always nil.
type defaults struct {
	extension extensionFile
	provider  providerFile

	extensionPjsip map[string]PjsipSection
	providerPjsip  map[string]PjsipSection
}

// loadDefaults reads defaults.toml. [extension] has the same structure as
// extensions/*.toml, and [provider] the same as providers/*.toml.
func (st *Station) loadDefaults() []error {
	path := filepath.Join(st.Dir, "defaults.toml")
	var f struct {
		Extension extensionFile `toml:"extension"`
		Provider  providerFile  `toml:"provider"`
	}
	md, err := toml.DecodeFile(path, &f)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return []error{fmt.Errorf("%s: %w", path, err)}
	}
	extBase, provBase := toml.Key{"extension", "pjsip"}, toml.Key{"provider", "pjsip"}
	st.warnUndecoded(path, md, extBase, provBase)

	var errs, perrs []error
	d := &st.defaults
	d.extensionPjsip, perrs = pjsipSections(md, path, extBase, f.Extension.Pjsip, extensionKeys, "extensions")
	errs = append(errs, perrs...)
	d.providerPjsip, perrs = pjsipSections(md, path, provBase, f.Provider.Pjsip, registerKeys, "trunks")
	errs = append(errs, perrs...)
	f.Extension.Pjsip, f.Provider.Pjsip = nil, nil
	d.extension, d.provider = f.Extension, f.Provider
	return errs
}
