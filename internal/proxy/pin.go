// pin.go holds a trusted route's pin on the program's own Authorization header:
// the files that hold the tokens the route accepts, their read, and the check of a request's header against them.

package proxy

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
)

// tokenFieldForm says how a token's field path is written, for a refusal to show.
const tokenFieldForm = "a field path is the names of nested JSON object members joined by `.`, such as `oauth.accessToken`"

// TokenSource is a file holding a token the program's own Authorization header may carry, and where the token sits in it.
type TokenSource struct {
	// File is the absolute path of the file.
	File string
	// Field is the path of the JSON string member holding the token, nested member names joined by `.`.
	// An empty Field takes the whole file, trimmed of the white space around it.
	Field string
}

// CheckTokenField refuses field unless it is member names joined by `.`, none of them empty.
// An empty field, which takes the whole file, passes.
func CheckTokenField(field string) error {
	if field == "" {
		return nil
	}
	for member := range strings.SplitSeq(field, ".") {
		if member == "" {
			return errors.New(tokenFieldForm)
		}
	}
	return nil
}

// readToken answers the token source holds, reading its file now, so a token rewritten in the file counts at once.
// It fails for a file it cannot read, and under a field path for one that is not JSON or holds no token there.
// Without a field path it fails for a file holding nothing but white space.
// It fails for a token holding a line break, which no header can carry.
// No failure shows the file's content.
func readToken(source TokenSource) (string, error) {
	content, err := os.ReadFile(source.File)
	if err != nil {
		return "", err
	}
	if source.Field == "" {
		token := strings.TrimSpace(string(content))
		if token == "" {
			return "", fmt.Errorf("the file %s holds no token", source.File)
		}
		if strings.ContainsAny(token, "\r\n") {
			return "", fmt.Errorf("the file %s holds a line break inside its token", source.File)
		}
		return token, nil
	}
	var value any
	if json.Unmarshal(content, &value) != nil {
		return "", fmt.Errorf("the file %s is not JSON", source.File)
	}
	for member := range strings.SplitSeq(source.Field, ".") {
		object, isObject := value.(map[string]any)
		if !isObject {
			value = nil
			break
		}
		value = object[member]
	}
	token, isString := value.(string)
	if !isString || token == "" {
		return "", fmt.Errorf("the file %s holds no token at the field %s", source.File, source.Field)
	}
	if strings.ContainsAny(token, "\r\n") {
		return "", fmt.Errorf("the file %s holds a line break inside its token", source.File)
	}
	return token, nil
}

// authorizationRefusal answers why route refuses a request with the headers header, or empty when its pin passes it.
// A route without token sources passes every request.
// Otherwise the request must carry one Authorization header of a scheme, one space and a token.
// The token must equal one the route's sources hold, which it reads at this call.
// A source it cannot read refuses every request, and the reason says why.
// No reason shows a token.
func authorizationRefusal(header http.Header, route Route) string {
	if len(route.AcceptedTokens) == 0 {
		return ""
	}
	accepted := make([]string, 0, len(route.AcceptedTokens))
	for _, source := range route.AcceptedTokens {
		token, err := readToken(source)
		if err != nil {
			return fmt.Sprintf("the route %s cannot read the tokens it accepts: %v", route.Name, err)
		}
		accepted = append(accepted, token)
	}
	mismatch := fmt.Sprintf("the request's Authorization matches no token the route %s accepts", route.Name)
	values := header.Values("Authorization")
	if len(values) != 1 {
		return mismatch
	}
	_, token, found := strings.Cut(values[0], " ")
	if !found || token == "" {
		return mismatch
	}
	for _, want := range accepted {
		if subtle.ConstantTimeCompare([]byte(token), []byte(want)) == 1 {
			return ""
		}
	}
	return mismatch
}
