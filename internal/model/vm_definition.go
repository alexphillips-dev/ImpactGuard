package model

import "strings"

const (
	LibvirtDefinitionSource   = "libvirt domain XML"
	VMCurrentDefinitionSuffix = " in the current definition."
	VMSavedDefinitionSuffix   = " in the saved definition."
)

// VMDefinitionView identifies which libvirt XML view produced a dependency.
func VMDefinitionView(evidence Evidence) string {
	if evidence.Source != LibvirtDefinitionSource {
		return ""
	}
	switch {
	case strings.HasSuffix(evidence.Detail, VMCurrentDefinitionSuffix):
		return "current"
	case strings.HasSuffix(evidence.Detail, VMSavedDefinitionSuffix):
		return "saved"
	default:
		return ""
	}
}
