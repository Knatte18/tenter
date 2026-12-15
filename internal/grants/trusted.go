// trusted.go holds a proxy section's trusted routes and unix listener: their shapes and checks.
// It also holds a route's token files and the read of a route's credential.

package grants

import (
	"fmt"
	"maps"
	"os"
	"regexp"
	"slices"
	"strings"

	"github.com/Knatte18/tenter/internal/proxy"
)

// routeNamePattern is what a trusted route's name must match, since it opens the path of the route's requests.
var routeNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

// hostNamePattern is what a trusted route's upstream must match: a DNS host name, with no scheme, port or path.
var hostNamePattern = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9-]*[A-Za-z0-9])?(\.[A-Za-z0-9]([A-Za-z0-9-]*[A-Za-z0-9])?)*$`)

// headerNamePattern is what a header name must match: an HTTP token.
var headerNamePattern = regexp.MustCompile("^[!#$%&'*+.^_`|~0-9A-Za-z-]+$")

// TrustedRoute is a proxy section's trusted route: a host the proxy forwards plain HTTP to over TLS.
// The proxy adds the caller's credential and lets through only the requests the route allows.
type TrustedRoute struct {
	// Upstream is the host name the route forwards to, on port 443.
	Upstream string `yaml:"upstream"`
	// Credential is the header the route sets and the file holding its value.
	// A route that sets AuthorizationTokens may leave it out, and then adds no header.
	Credential CredentialPolicy `yaml:"credential"`
	// Headers lists the request headers the route forwards beside the standard ones.
	Headers []string `yaml:"headers"`
	// Allow lists the method and path patterns, such as `GET /org/**`, of which a request must match one.
	Allow []string `yaml:"allow"`
	// DenyBody lists the body selectors, such as `tools[].type=web_fetch*`, that refuse a JSON body one matches.
	DenyBody []string `yaml:"deny_body"`
	// AuthorizationTokens lists the files holding the tokens the program's own Authorization header may carry.
	// When it is set, the route forwards a request only when its Authorization carries one of their tokens.
	AuthorizationTokens []TokenFile `yaml:"authorization_tokens"`
}

// TokenFile is a file holding a token the program's own Authorization header may carry on a trusted route.
type TokenFile struct {
	// File is the path of the file, absolute or opening with `~` or a declared placeholder `${<name>}`.
	File string `yaml:"file"`
	// Field is the path of the JSON string member holding the token, nested member names joined by `.`.
	// Without it the token is the whole file, trimmed of the white space around it.
	Field string `yaml:"field"`
}

// CredentialPolicy is a trusted route's credential: the header the route sets and the file holding its value.
type CredentialPolicy struct {
	// Header is the request header the route sets to the credential.
	Header string `yaml:"header"`
	// File is the path of the file holding the credential, absolute or opening with `~` or a declared placeholder.
	File string `yaml:"file"`
	// Field, when set, is the path of the JSON string member holding the credential, nested member names joined by `.`.
	// The proxy then reads the file at each request, so a credential renewed there counts at the next request.
	// Without it the credential is the whole file, read once at the start.
	Field string `yaml:"field"`
	// Scheme, which needs Field, opens the header's value, one space before the credential, as `Bearer` does.
	Scheme string `yaml:"scheme"`
}

// checkTrusted refuses a unix_socket path neither absolute nor opening with `~`,
// and a route checkTrustedRoute refuses against declared, the grants file's placeholders.
// It refuses two routes naming one upstream, case-folded, in a proxy section that sets unix_socket.
func checkTrusted(proxyPolicy ProxyPolicy, declared map[string]Placeholder) error {
	if proxyPolicy.UnixSocket != "" {
		if _, err := ExpandGrantPath(proxyPolicy.UnixSocket, GrantPlaces{Home: "/h"}); err != nil {
			return fmt.Errorf("sets network.proxy.unix_socket to %q, which is neither absolute nor opens with %s",
				proxyPolicy.UnixSocket, homePlaceholder)
		}
	}
	routeOfUpstream := map[string]string{}
	for _, name := range slices.Sorted(maps.Keys(proxyPolicy.Trusted)) {
		route := proxyPolicy.Trusted[name]
		if err := checkTrustedRoute(name, route, declared); err != nil {
			return err
		}
		upstream := strings.ToLower(route.Upstream)
		if other, taken := routeOfUpstream[upstream]; taken && proxyPolicy.UnixSocket != "" {
			return fmt.Errorf("sets network.proxy.unix_socket with the trusted routes %s and %s both naming the upstream %s; "+
				"the unix listener routes a request by its Host header to one route alone", other, name, route.Upstream)
		}
		routeOfUpstream[upstream] = name
	}
	return nil
}

// checkTrustedRoute refuses the route named name unless its name is letters, digits, `.`, `_` and `-`.
// The name must open with a letter or digit.
// It refuses a route without an upstream or an allow pattern.
// It refuses one without a credential header or file, unless it sets authorization_tokens and no credential at all.
// It refuses an upstream that is no host name and a header name that is no HTTP token.
// It refuses a credential checkCredential refuses against declared, the grants file's placeholders.
// It refuses a malformed allow pattern or body selector.
// It refuses authorization_tokens checkAuthorizationTokens refuses against declared.
func checkTrustedRoute(name string, route TrustedRoute, declared map[string]Placeholder) error {
	key := "network.proxy.trusted." + name
	credentialless := route.Credential == CredentialPolicy{} && len(route.AuthorizationTokens) > 0
	switch {
	case !routeNamePattern.MatchString(name):
		return fmt.Errorf("names the trusted route %q under network.proxy.trusted; "+
			"a route's name is letters, digits, `.`, `_` and `-`, opening with a letter or digit", name)
	case route.Upstream == "":
		return fmt.Errorf("sets no %s.upstream", key)
	case !hostNamePattern.MatchString(route.Upstream):
		return fmt.Errorf("sets %s.upstream to %q, which is no host name", key, route.Upstream)
	case credentialless:
	case route.Credential.Header == "":
		return fmt.Errorf("sets no %s.credential.header; only a route with authorization_tokens may leave out its credential",
			key)
	case !headerNamePattern.MatchString(route.Credential.Header):
		return fmt.Errorf("sets %s.credential.header to %q, which is no header name", key, route.Credential.Header)
	case route.Credential.File == "":
		return fmt.Errorf("sets no %s.credential.file", key)
	}
	if len(route.Allow) == 0 {
		return fmt.Errorf("sets no %s.allow; a route without a pattern forwards nothing", key)
	}
	if !credentialless {
		if err := checkCredential(key, route.Credential, declared); err != nil {
			return err
		}
	}
	for _, header := range route.Headers {
		if !headerNamePattern.MatchString(header) {
			return fmt.Errorf("lists %q under %s.headers, which is no header name", header, key)
		}
	}
	for _, pattern := range route.Allow {
		if err := proxy.CheckAllowPattern(pattern); err != nil {
			return fmt.Errorf("lists %q under %s.allow: %w", pattern, key, err)
		}
	}
	for _, selector := range route.DenyBody {
		if err := proxy.CheckBodySelector(selector); err != nil {
			return fmt.Errorf("lists %q under %s.deny_body: %w", selector, key, err)
		}
	}
	return checkAuthorizationTokens(key, route, declared)
}

// checkCredential refuses credential, of the route named by key, with a file checkRouteFile refuses against declared.
// It refuses a malformed field path, and a scheme without a field or one that is no HTTP token.
func checkCredential(key string, credential CredentialPolicy, declared map[string]Placeholder) error {
	if err := checkRouteFile(key+".credential.file", credential.File, declared); err != nil {
		return err
	}
	if err := proxy.CheckTokenField(credential.Field); err != nil {
		return fmt.Errorf("sets %s.credential.field to %q: %w", key, credential.Field, err)
	}
	switch {
	case credential.Scheme != "" && credential.Field == "":
		return fmt.Errorf("sets %s.credential.scheme without %s.credential.field; "+
			"a credential read whole is the header's whole value", key, key)
	case credential.Scheme != "" && !headerNamePattern.MatchString(credential.Scheme):
		return fmt.Errorf("sets %s.credential.scheme to %q, which is no HTTP token", key, credential.Scheme)
	}
	return nil
}

// checkRouteFile refuses file, the value of key, unless it is absolute or opens with `~` or a declared placeholder.
// declared holds the grants file's placeholders.
// It refuses a `${` anywhere but at file's opening.
func checkRouteFile(key, file string, declared map[string]Placeholder) error {
	name, _, err := splitPlaceholder(file)
	if err != nil {
		return fmt.Errorf("sets %s, which %w", key, err)
	}
	if _, known := declared[name]; name != "" && !known {
		return fmt.Errorf("sets %s to %q, whose placeholder ${%s} the grants file does not declare under placeholders",
			key, file, name)
	}
	if _, err := ExpandGrantPath(file, placeholderStand(declared)); err != nil {
		return fmt.Errorf("sets %s to %q, which is neither absolute nor opens with %s or a declared placeholder",
			key, file, homePlaceholder)
	}
	return nil
}

// checkAuthorizationTokens refuses route's authorization_tokens unless route forwards the program's own Authorization.
// A route forwards it when its headers list Authorization and its credential header is another.
// It refuses an entry without a file, and one with a file checkRouteFile refuses against declared.
// It refuses a malformed field path.
// A refusal names the route by key.
func checkAuthorizationTokens(key string, route TrustedRoute, declared map[string]Placeholder) error {
	if len(route.AuthorizationTokens) == 0 {
		return nil
	}
	isAuthorization := func(header string) bool { return strings.EqualFold(header, "Authorization") }
	switch {
	case !slices.ContainsFunc(route.Headers, isAuthorization):
		return fmt.Errorf("sets %s.authorization_tokens without Authorization under %s.headers; "+
			"the tokens pin the Authorization the program sends, which the route then forwards", key, key)
	case isAuthorization(route.Credential.Header):
		return fmt.Errorf("sets %s.authorization_tokens with Authorization as %s.credential.header, "+
			"which replaces the Authorization the tokens pin", key, key)
	}
	for i, token := range route.AuthorizationTokens {
		entry := fmt.Sprintf("%s.authorization_tokens[%d]", key, i)
		if token.File == "" {
			return fmt.Errorf("sets no %s.file", entry)
		}
		if err := checkRouteFile(entry+".file", token.File, declared); err != nil {
			return err
		}
		if err := proxy.CheckTokenField(token.Field); err != nil {
			return fmt.Errorf("sets %s.field to %q: %w", entry, token.Field, err)
		}
	}
	return nil
}

// ReadCredential answers the credential the file at path holds: the file's content, trimmed of its final newline.
// It fails for a file it cannot read, a file holding no credential, and a credential holding a line break.
// No failure shows the credential.
func ReadCredential(path string) (string, error) {
	content, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("tenter: read the credential file %s: %w", path, err)
	}
	credential := strings.TrimSuffix(string(content), "\n")
	switch {
	case credential == "":
		return "", fmt.Errorf("tenter: the credential file %s holds no credential", path)
	case strings.ContainsAny(credential, "\r\n"):
		return "", fmt.Errorf("tenter: the credential file %s holds a line break inside its credential", path)
	}
	return credential, nil
}
