package collector

import (
	"bytes"
	"encoding/json"
	"io"
	"net"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/alexphillips-dev/ImpactGuard/internal/model"
)

const (
	maxCaddyRouteDepth = 16
	maxCaddyHandlers   = 1024
	maxCaddyJSONDepth  = maxCaddyRouteDepth*4 + 16
)

var (
	operatorJSONFile = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,120}\.json$`)
	caddyDNSLabel    = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]{0,61}[A-Za-z0-9])?$`)
)

type operatorCaddyConfig struct {
	Container string `json:"container"`
	File      string `json:"file"`
}

func (c operatorCaddyConfig) valid() bool {
	return operatorContainerName.MatchString(c.Container) && operatorJSONFile.MatchString(c.File) &&
		!strings.EqualFold(c.File, operatorDependenciesFile)
}

type caddyHTTPRoute struct {
	Handle []struct {
		Handler   string           `json:"handler"`
		Routes    []caddyHTTPRoute `json:"routes"`
		Dynamic   *struct{}        `json:"dynamic_upstreams"`
		Upstreams []struct {
			Dial string `json:"dial"`
		} `json:"upstreams"`
	} `json:"handle"`
}

// Read only static dial addresses from the standard Caddy HTTP route tree.
// Other app configuration, request matchers and credentials are discarded.
func parseCaddyUpstreams(data []byte) (hosts map[string]bool, unsupported, valid bool) {
	var config struct {
		Apps struct {
			HTTP struct {
				Servers map[string]struct {
					Routes []caddyHTTPRoute `json:"routes"`
				} `json:"servers"`
			} `json:"http"`
		} `json:"apps"`
	}
	if len(data) > maxOperatorCatalogBytes || !validCaddyJSON(data) || json.Unmarshal(data, &config) != nil || config.Apps.HTTP.Servers == nil {
		return nil, false, false
	}
	hosts = make(map[string]bool)
	handlers := 0
	var visit func([]caddyHTTPRoute, int) bool
	visit = func(routes []caddyHTTPRoute, depth int) bool {
		if depth > maxCaddyRouteDepth {
			return false
		}
		for _, route := range routes {
			for _, item := range route.Handle {
				handlers++
				if handlers > maxCaddyHandlers {
					return false
				}
				switch item.Handler {
				case "subroute":
					if !visit(item.Routes, depth+1) {
						return false
					}
				case "reverse_proxy":
					if item.Dynamic != nil || len(item.Upstreams) == 0 {
						unsupported = true
						continue
					}
					for _, upstream := range item.Upstreams {
						host, port, err := net.SplitHostPort(upstream.Dial)
						host = strings.TrimSuffix(host, ".")
						portNumber, portErr := strconv.ParseUint(port, 10, 16)
						if err != nil || portErr != nil || portNumber == 0 || !caddyDNSLabel.MatchString(host) || strings.EqualFold(host, "localhost") {
							unsupported = true
							continue
						}
						hosts[strings.ToLower(host)] = true
						if len(hosts) > maxOperatorDependencies {
							return false
						}
					}
				}
			}
		}
		return true
	}
	for _, server := range config.Apps.HTTP.Servers {
		if !visit(server.Routes, 0) {
			return nil, false, false
		}
	}
	return hosts, unsupported, true
}

// Caddy includes named objects and HTTP headers with mixed-case keys. Check
// those without applying the graph document's lowercase-only field rules.
func validCaddyJSON(data []byte) bool {
	if !utf8.Valid(data) {
		return false
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	if !checkCaddyJSONValue(decoder, 0) {
		return false
	}
	_, err := decoder.Token()
	return err == io.EOF
}

func checkCaddyJSONValue(decoder *json.Decoder, depth int) bool {
	if depth > maxCaddyJSONDepth {
		return false
	}
	token, err := decoder.Token()
	if err != nil {
		return false
	}
	switch token {
	case json.Delim('{'):
		keys := make(map[string]bool)
		for decoder.More() {
			key, err := decoder.Token()
			name, ok := key.(string)
			if err != nil || !ok {
				return false
			}
			folded := strings.ToLower(strings.ToUpper(name))
			if keys[folded] || !checkCaddyJSONValue(decoder, depth+1) {
				return false
			}
			keys[folded] = true
		}
	case json.Delim('['):
		for decoder.More() {
			if !checkCaddyJSONValue(decoder, depth+1) {
				return false
			}
		}
	default:
		return true
	}
	_, err = decoder.Token()
	return err == nil
}

func matchCaddyUpstreams(docker model.Graph, from model.Node, hosts map[string]bool) ([]model.Node, bool) {
	if len(hosts) == 0 {
		return nil, false
	}
	networks := make(map[string]bool)
	names := make(map[string]model.Node)
	for _, n := range docker.Nodes {
		if n.Kind == "container" && caddyDNSLabel.MatchString(n.Name) {
			name := strings.ToLower(n.Name)
			if _, duplicate := names[name]; duplicate {
				names[name] = model.Node{}
			} else {
				names[name] = model.Node{ID: n.ID, Kind: n.Kind, Name: n.Name}
			}
		}
		if n.Kind == "network" && n.Attributes["namespace"] == "docker" {
			id, verified := strings.CutPrefix(n.ID, "docker-network:")
			if verified && dockerNetworkID.MatchString(id) && n.Attributes[model.DockerNetworkInventoryAttribute] != "missing" {
				switch n.Name {
				case "", "bridge", "host", "none", "ingress":
				default:
					networks[n.ID] = true
				}
			}
		}
	}
	// One active Docker network gives the proxy an unambiguous network scope.
	// Active attachments are a compatibility check on explicit Caddy intent.
	var network string
	for _, edge := range docker.Edges {
		if edge.From == from.ID && edge.Relation == "attached_to" && edge.Confidence == "observed" {
			if network != "" && network != edge.To || !networks[edge.To] {
				return nil, true
			}
			network = edge.To
		}
	}
	if network == "" {
		return nil, true
	}
	attached := make(map[string]bool)
	for _, edge := range docker.Edges {
		if edge.To == network && edge.Relation == "attached_to" && edge.Confidence == "observed" {
			attached[edge.From] = true
		}
	}
	var targets []model.Node
	unmatched := false
	for name := range hosts {
		target := names[name]
		if target.ID == "" || target.ID == from.ID || !attached[target.ID] {
			unmatched = true
			continue
		}
		targets = append(targets, target)
	}
	return targets, unmatched
}
