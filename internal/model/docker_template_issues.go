package model

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

const MaxDockerTemplateIssues = 501 // One row per inspected file, plus one collection limit.

const (
	DockerTemplateEntryType      = "docker_template_entry_type"
	DockerTemplateTooLarge       = "docker_template_too_large"
	DockerTemplateReadFailed     = "docker_template_read_failed"
	DockerTemplateChanged        = "docker_template_changed"
	DockerTemplateXMLInvalid     = "docker_template_xml_invalid"
	DockerTemplateDuplicateName  = "docker_template_duplicate_name"
	DockerTemplatePathsInvalid   = "docker_template_paths_invalid"
	DockerTemplatePortsInvalid   = "docker_template_ports_invalid"
	DockerTemplateNetworkInvalid = "docker_template_network_invalid"
	DockerTemplateScanLimit      = "docker_template_scan_limit"
)

// DockerTemplateIssue contains a local filename for display in the authenticated
// WebGUI. Support exports must project fixed reason counts without the filename.
type DockerTemplateIssue struct {
	File    string   `json:"file,omitempty"`
	Reasons []string `json:"reasons"`
}

type DockerTemplateIssues []DockerTemplateIssue

// ReportCoverage omits local file names from portable analysis results.
func ReportCoverage(coverage []Coverage) []Coverage {
	rows := append([]Coverage{}, coverage...)
	for i := range rows {
		rows[i].TemplateIssues = nil
	}
	return rows
}

func KnownDockerTemplateIssueReason(reason string) bool {
	switch reason {
	case DockerTemplateEntryType, DockerTemplateTooLarge, DockerTemplateReadFailed, DockerTemplateChanged,
		DockerTemplateXMLInvalid, DockerTemplateDuplicateName, DockerTemplatePathsInvalid, DockerTemplatePortsInvalid,
		DockerTemplateNetworkInvalid, DockerTemplateScanLimit:
		return true
	default:
		return false
	}
}

func ValidDockerTemplateIssueFile(name string) bool {
	return len(name) <= 255 && utf8.ValidString(name) && strings.HasPrefix(name, "my-") &&
		strings.HasSuffix(name, ".xml") && !strings.ContainsAny(name, "/\\") &&
		strings.IndexFunc(name, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) }) == -1
}

func (issues DockerTemplateIssues) valid() bool {
	if len(issues) == 0 || len(issues) > MaxDockerTemplateIssues {
		return false
	}
	for _, issue := range issues {
		if (issue.File != "" && !ValidDockerTemplateIssueFile(issue.File)) || len(issue.Reasons) == 0 || len(issue.Reasons) > 10 {
			return false
		}
		seen := make(map[string]bool, len(issue.Reasons))
		for _, reason := range issue.Reasons {
			if !KnownDockerTemplateIssueReason(reason) || seen[reason] {
				return false
			}
			seen[reason] = true
		}
	}
	return true
}
