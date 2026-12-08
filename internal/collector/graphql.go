package collector

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"strings"
	"time"

	"github.com/alexphillips-dev/ImpactGuard/internal/model"
)

const (
	unraidAPISource  = "unraid-api"
	unraidAPIURL     = "http://localhost/graphql"
	unraidAPIKeyDir  = "/run/impactguard"
	unraidAPIKeyFile = "unraid-api.key"
	unraidAPISocket  = "/var/run/unraid-api.sock"
	unraidAPITimeout = time.Second
	maxAPIKeyBytes   = 512
	maxAPIReplyBytes = 256 << 10

	// These selections appear in the tagged schemas for API 4.37.7 and
	// 4.37.12. Separate requests allow independent permission failures,
	// including older versions whose Docker and VM roots are non-null.
	arrayStatusQuery  = "query ImpactGuardArrayStatus { array { state disks { name status } } }"
	dockerStatusQuery = "query ImpactGuardDockerStatus { docker { containers { id state } } }"
	vmStatusQuery     = "query ImpactGuardVMStatus { vms { domains { id state } } }"
)

// CollectUnraidGraphQL supplements existing captured identities with status
// observations. Its key file explicitly enables collection for this boot.
func CollectUnraidGraphQL(ctx context.Context, base model.Graph) (model.Graph, error) {
	return collectUnraidGraphQL(ctx, base, time.Now(), func() ([]byte, error) {
		return readUnraidAPIKey(unraidAPIKeyDir)
	}, func() string {
		version, err := readStorageState(ctx, "/etc/unraid-version")
		if err != nil {
			return ""
		}
		return strings.TrimSpace(string(version))
	}, newUnraidGraphQLClient)
}

type nativeStatusFacts struct {
	field      string
	byNode     map[string]string
	arrayState string
	read       bool
	partial    bool
}

func collectUnraidGraphQL(ctx context.Context, base model.Graph, now time.Time, readKey func() ([]byte, error),
	readVersion func() string, openClient func() (*http.Client, func()),
) (model.Graph, error) {
	if err := ctx.Err(); err != nil {
		return model.Graph{}, err
	}
	when := now.UTC().Format(time.RFC3339Nano)
	result := model.Graph{SchemaVersion: "1.0", CollectedAt: when, Origin: unraidAPISource}
	finish := func(state, detail string) (model.Graph, error) {
		if state != "" {
			result.Coverage = []model.Coverage{{Source: unraidAPISource, Status: state, Detail: detail, ObservedAt: when}}
		}
		result.Normalize()
		return result, result.Validate()
	}

	rawKey, err := readKey()
	if errors.Is(err, fs.ErrNotExist) {
		return finish("", "")
	}
	key := strings.TrimSpace(string(rawKey))
	clear(rawKey)
	if err != nil || !validUnraidAPIKey(key) {
		return finish("unavailable", "The local Unraid API key could not be read safely.")
	}
	version, _, _ := strings.Cut(readVersion(), "\n")
	switch strings.TrimSpace(version) {
	case `version="7.2.9"`, "version=7.2.9", `version="7.3.6"`, "version=7.3.6", `version="7.4.1"`, "version=7.4.1":
	default:
		return finish("unavailable", "Native Unraid API integration has not been verified for this Unraid version.")
	}
	if deadline, ok := ctx.Deadline(); ok && time.Until(deadline) <= 2*unraidAPITimeout {
		return finish("unavailable", "The native Unraid API did not return usable status observations.")
	}
	timed, cancel := context.WithTimeout(ctx, unraidAPITimeout)
	defer cancel()
	client, closeClient := openClient()
	defer closeClient()
	queries := []struct {
		query  string
		decode func(json.RawMessage) nativeStatusFacts
	}{
		{arrayStatusQuery, decodeNativeArrayStatus},
		{dockerStatusQuery, decodeNativeDockerStatus},
		{vmStatusQuery, decodeNativeVMStatus},
	}
	replies := make(chan nativeStatusFacts, len(queries))
	for _, query := range queries {
		go func() {
			raw, partial := requestUnraidGraphQL(timed, client, key, query.query)
			facts := query.decode(raw)
			facts.partial = facts.partial || partial
			replies <- facts
		}()
	}
	all := make([]nativeStatusFacts, 0, len(queries))
	read, partial := false, false
	for range queries {
		reply := <-replies
		all = append(all, reply)
		read = read || reply.read
		partial = partial || reply.partial || !reply.read
	}
	if !read {
		return finish("unavailable", "The native Unraid API did not return usable status observations.")
	}

	counts := make(map[string]int)
	for _, node := range base.Nodes {
		counts[node.ID]++
	}
	for _, node := range base.Nodes {
		if counts[node.ID] != 1 {
			continue
		}
		attrs := map[string]string{}
		for _, fact := range all {
			if fact.arrayState != "" && (node.Kind == "pool" || node.Kind == "disk") {
				attrs["unraid_api_array_state"] = fact.arrayState
			}
			// Recheck the kind as well as the canonical identity.
			if status, ok := fact.byNode[node.ID]; ok && nativeStatusKind(fact.field) == node.Kind {
				attrs[fact.field] = status
			}
		}
		if len(attrs) > 0 {
			result.Nodes = append(result.Nodes, model.Node{ID: node.ID, Kind: node.Kind, Name: node.Name, Attributes: attrs})
		}
	}
	if partial {
		return finish("partial", "The native Unraid API status query was incomplete.")
	}
	return finish("complete", "Native Unraid API status observations were read.")
}

func validUnraidAPIKey(key string) bool {
	if len(key) == 0 || len(key) > maxAPIKeyBytes {
		return false
	}
	for _, ch := range key {
		if ch < '!' || ch > '~' {
			return false
		}
	}
	return true
}

func requestUnraidGraphQL(ctx context.Context, client *http.Client, key, query string) (json.RawMessage, bool) {
	requestBody, _ := json.Marshal(struct {
		Query string `json:"query"`
	}{query})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, unraidAPIURL, strings.NewReader(string(requestBody)))
	if err != nil {
		return nil, true
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Origin", "http://localhost")
	req.Header.Set("x-api-key", key)
	res, err := client.Do(req)
	if err != nil {
		return nil, true
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK || res.ContentLength > maxAPIReplyBytes {
		return nil, true
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, maxAPIReplyBytes+1))
	if err != nil || len(raw) > maxAPIReplyBytes {
		return nil, true
	}
	var reply struct {
		Data   json.RawMessage   `json:"data"`
		Errors []json.RawMessage `json:"errors"`
	}
	if json.Unmarshal(raw, &reply) != nil {
		return nil, true
	}
	return reply.Data, len(reply.Errors) > 0
}

type nativeAPIResource struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	State  string `json:"state"`
	Status string `json:"status"`
}

// Decode each record independently, retaining usable status facts when one
// entry is missing or malformed. Repeated identities are discarded.
func nativeStatusRows(field string, rows []json.RawMessage, identify func(nativeAPIResource) (string, string)) nativeStatusFacts {
	result := nativeStatusFacts{field: field, byNode: map[string]string{}}
	seen := map[string]bool{}
	for _, raw := range rows {
		var row nativeAPIResource
		if json.Unmarshal(raw, &row) != nil {
			result.partial = true
			continue
		}
		id, value := identify(row)
		if id == "" || seen[id] || value == "" {
			result.partial = true
			delete(result.byNode, id)
		} else {
			result.byNode[id] = value
		}
		seen[id] = true
	}
	result.read = rows != nil && (len(rows) == 0 || len(result.byNode) != 0)
	return result
}

func decodeNativeArrayStatus(data json.RawMessage) nativeStatusFacts {
	var reply struct {
		Array *struct {
			State string            `json:"state"`
			Disks []json.RawMessage `json:"disks"`
		} `json:"array"`
	}
	if json.Unmarshal(data, &reply) != nil || reply.Array == nil {
		return nativeStatusFacts{}
	}
	facts := nativeStatusRows("unraid_api_disk_status", reply.Array.Disks, func(row nativeAPIResource) (string, string) {
		if !unraidDataDisk.MatchString(row.Name) {
			return "", ""
		}
		status := ""
		switch row.Status {
		case "DISK_OK", "DISK_NP", "DISK_NP_MISSING", "DISK_INVALID", "DISK_WRONG",
			"DISK_DSBL", "DISK_NP_DSBL", "DISK_DSBL_NEW", "DISK_NEW":
			status = strings.ToLower(row.Status)
		}
		return model.StableID("disk", row.Name), status
	})
	switch reply.Array.State {
	case "STARTED", "STOPPED", "NEW_ARRAY", "RECON_DISK", "DISABLE_DISK", "SWAP_DSBL",
		"INVALID_EXPANSION", "PARITY_NOT_BIGGEST", "TOO_MANY_MISSING_DISKS", "NEW_DISK_TOO_SMALL", "NO_DATA_DISKS":
		facts.arrayState = strings.ToLower(reply.Array.State)
	}
	facts.partial = facts.partial || facts.arrayState == "" || !facts.read
	facts.read = facts.arrayState != "" || len(facts.byNode) != 0
	return facts
}

func decodeNativeDockerStatus(data json.RawMessage) nativeStatusFacts {
	var reply struct {
		Docker *struct {
			Containers []json.RawMessage `json:"containers"`
		} `json:"docker"`
	}
	if json.Unmarshal(data, &reply) != nil || reply.Docker == nil {
		return nativeStatusFacts{}
	}
	return nativeStatusRows("unraid_api_docker_state", reply.Docker.Containers, func(row nativeAPIResource) (string, string) {
		id := unraidAPIRawID(row.ID)
		if !dockerID.MatchString(id) {
			return "", ""
		}
		state := ""
		switch row.State {
		case "RUNNING", "PAUSED", "EXITED":
			state = strings.ToLower(row.State)
		}
		return "container:" + id, state
	})
}

func decodeNativeVMStatus(data json.RawMessage) nativeStatusFacts {
	var reply struct {
		VMs *struct {
			Domains []json.RawMessage `json:"domains"`
		} `json:"vms"`
	}
	if json.Unmarshal(data, &reply) != nil || reply.VMs == nil {
		return nativeStatusFacts{}
	}
	return nativeStatusRows("unraid_api_vm_state", reply.VMs.Domains, func(row nativeAPIResource) (string, string) {
		id := strings.ToLower(unraidAPIRawID(row.ID))
		if !libvirtUUID.MatchString(id) {
			return "", ""
		}
		state := ""
		switch row.State {
		case "NOSTATE", "RUNNING", "IDLE", "PAUSED", "SHUTDOWN", "SHUTOFF", "CRASHED", "PMSUSPENDED":
			state = strings.ToLower(row.State)
		}
		return model.StableID("vm", id), state
	})
}

func unraidAPIRawID(id string) string {
	// Upstream's scalar prefixes the raw opaque identifier with an
	// instance ID. Retain only the verified raw resource identity.
	if _, raw, found := strings.Cut(id, ":"); found {
		return raw
	}
	return id
}

func nativeStatusKind(field string) string {
	switch field {
	case "unraid_api_disk_status":
		return "disk"
	case "unraid_api_docker_state":
		return "container"
	case "unraid_api_vm_state":
		return "vm"
	default:
		return ""
	}
}
