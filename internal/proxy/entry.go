// entry.go judges the requests to an address with rules, and puts the real key in the place of the false one.

package proxy

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/tenter/internal/login"
	"github.com/Knatte18/tenter/internal/netlog"
	"github.com/Knatte18/tenter/internal/place"
	"github.com/Knatte18/tenter/internal/program"
)

// loginHeaders holds the headers that often hold a login, and that a request with a real key never brings from the tent.
var loginHeaders = []string{"Authorization", "Proxy-Authorization", "X-Api-Key", "Cookie"}

// longestHeadersWithLogin is how many bytes the request line and headers from a tent can take to an address with a login.
// Many servers take 8 KiB.
// Such a server refuses no request for its size while the real key and the added headers fit in the rest.
// The size at which a server refuses a request would tell how long the key is.
const longestHeadersWithLogin = 4 << 10

// entryHandler answers the requests of one tent to one address with rules.
type entryHandler struct {
	proxy *campProxy
	entry place.Entry
	// falseKey is that of the tent.
	falseKey string
	log      *netlog.Tent
	// waitForLogin waits until the entry's login, which has expired or cannot be read, is renewed, or ctx is done.
	waitForLogin func(ctx context.Context) program.WaitResult
}

// notPassedOn is why a request to an address with rules is not passed on.
type notPassedOn struct {
	code   int
	reason string
	// outcome is what the log says.
	outcome netlog.Outcome
	// isUnread means that the login file is there and cannot be read.
	isUnread bool
}

// Error implements error.
func (e *notPassedOn) Error() string {
	return e.reason
}

// notPassed returns a notPassedOn with the code, the outcome and the reason given.
func notPassed(code int, outcome netlog.Outcome, format string, arguments ...any) error {
	return &notPassedOn{code: code, reason: fmt.Sprintf(format, arguments...), outcome: outcome}
}

// ServeHTTP implements http.Handler.
func (handler *entryHandler) ServeHTTP(to http.ResponseWriter, request *http.Request) {
	entry := handler.entry
	asked := destination{address: addressOf(entry), scheme: "https", defaultPort: encryptedPort}
	record := func(outcome netlog.Outcome) {
		path := pathOf(request)
		if !strings.HasPrefix(path, "/") {
			// A full address can hold a password.
			path = ""
		}
		handler.log.Add(netlog.Request{Address: asked.logged(), Method: request.Method, Path: path, Outcome: outcome})
	}
	change, err := handler.judge(request)
	var refused *notPassedOn
	if errors.As(err, &refused) {
		record(refused.outcome)
		reason := refused.reason
		if refused.isUnread {
			reason += ", so try again, and when that does not help, someone must log in outside the tent"
		}
		http.Error(to, "tenter's proxy does not pass this request on: "+reason, refused.code)
		return
	}
	if entry.Login == nil {
		handler.proxy.passOn(to, request, asked, record, change)
		return
	}
	handler.proxy.passOn(withoutCookies{to}, request, asked, record, change)
	// What is left in the header now goes out after the answer.
	delete(to.Header(), setCookie)
	delete(to.Header(), http.TrailerPrefix+setCookie)
}

// pathOf returns what a request asks for, without what follows a question mark.
func pathOf(request *http.Request) string {
	path, _, _ := strings.Cut(request.RequestURI, "?")
	return path
}

// judge returns what must be changed in the request on the way out, and a notPassedOn when it must not go out.
func (handler *entryHandler) judge(request *http.Request) (change func(*http.Request), err error) {
	if len(request.Header["Upgrade"]) > 0 {
		return nil, notPassed(http.StatusUpgradeRequired, netlog.RefusedProtocol,
			"it asks for another protocol, and only ordinary requests are passed on")
	}
	if err := handler.checkHost(request.Host); err != nil {
		return nil, err
	}
	if err := handler.checkAllowed(request); err != nil {
		return nil, err
	}
	if handler.entry.Login == nil {
		return func(*http.Request) {}, nil
	}
	// This must come before the login file is read, so that neither the answer nor its time depends on the key.
	if err := checkHeaderSize(request); err != nil {
		return nil, err
	}
	wordBefore, err := handler.checkFalseKey(request.Header)
	if err != nil {
		return nil, err
	}
	filled, err := handler.waitAndReadLogin(request.Context(), wordBefore)
	if err != nil {
		return nil, err
	}
	return func(out *http.Request) {
		for _, name := range loginHeaders {
			out.Header.Del(name)
		}
		for name, values := range filled {
			out.Header[name] = values
		}
		// What comes after the body could hold any of these headers again.
		out.Trailer = nil
	}, nil
}

// waitAndReadLogin returns the headers that the entry fills in from its login file, once its key has not expired.
// wordBefore stands in front of the key.
// It gives a notPassedOn when the file cannot be used, or is not renewed in time.
func (handler *entryHandler) waitAndReadLogin(ctx context.Context, wordBefore string) (http.Header, error) {
	asked := handler.entry.Login
	for isReadAgain := false; ; isReadAgain = true {
		filled, err := readLogin(ctx, asked, wordBefore)
		var refused *notPassedOn
		if asked.Renew == nil || !errors.As(err, &refused) {
			return filled, err
		}
		// The daemon can read a file that this process cannot, as when this one has too many files open.
		// Asking about it each time would then never end.
		canAskForUnread := refused.isUnread && !isReadAgain
		if refused.outcome != netlog.RefusedLoginExpired && !canAskForUnread {
			return nil, err
		}
		switch handler.waitForLogin(ctx) {
		case program.Renewed:
			// The file is read again.
		case program.NotRenewed:
			if refused.isUnread {
				return nil, notPassed(http.StatusUnauthorized, refused.outcome,
					"%s, and renewing it has not helped, so someone must log in outside the tent", refused.reason)
			}
			return nil, err
		default:
			if refused.isUnread {
				return nil, err
			}
			return nil, notPassed(http.StatusServiceUnavailable, netlog.RefusedLoginRenewing,
				"the key in the login file %s has expired and is being renewed, so try again soon", asked.File)
		}
	}
}

// readLogin returns the headers that asked fills in from its login file as it is now.
// wordBefore stands in front of the key.
// It gives a notPassedOn when the file is missing or cannot be used, or when the key in it has expired.
func readLogin(ctx context.Context, asked *place.Login, wordBefore string) (http.Header, error) {
	file, err := login.Read(ctx, asked.File)
	if errors.Is(err, login.ErrMissing) {
		return nil, notPassed(http.StatusUnauthorized, netlog.RefusedLoginMissing,
			"the login file %s is missing, so someone must log in outside the tent", asked.File)
	} else if err != nil {
		return nil, &notPassedOn{code: http.StatusServiceUnavailable, outcome: netlog.RefusedLoginUnusable, isUnread: true,
			reason: fmt.Sprintf("the login file %s cannot be used now: %v", asked.File, err)}
	}
	if asked.Expires != nil {
		end, isKnown := file.End(asked.Expires)
		if !isKnown {
			return nil, notPassed(http.StatusUnauthorized, netlog.RefusedLoginExpired,
				"the login file %s has no end of the key that can be read at %s, so the key counts as expired, "+
					"and someone must log in outside the tent", asked.File, strings.Join(asked.Expires, "."))
		}
		if !time.Now().Before(end) {
			return nil, notPassed(http.StatusUnauthorized, netlog.RefusedLoginExpired,
				"the key in the login file %s has expired, so someone must log in outside the tent", asked.File)
		}
	}
	filled := http.Header{}
	key, isUsable := file.Key(asked.Key)
	if !isUsable {
		return nil, notPassed(http.StatusServiceUnavailable, netlog.RefusedLoginUnusable,
			"the login file %s has no key that can be sent at %s", asked.File, strings.Join(asked.Key, "."))
	}
	filled.Set(asked.Header, wordBefore+key)
	for _, added := range asked.Adds {
		text, isUsable := file.Text(added.Field)
		if !isUsable {
			return nil, notPassed(http.StatusServiceUnavailable, netlog.RefusedLoginUnusable,
				"the login file %s has no text for the header %s at %s", asked.File, added.Name, strings.Join(added.Field, "."))
		}
		filled.Set(added.Name, text)
	}
	return filled, nil
}

// checkHost gives a notPassedOn when a request that came encrypted to the entry's address names another host.
func (handler *entryHandler) checkHost(host string) error {
	own := addressOf(handler.entry)
	if !own.isTrusted || strings.EqualFold(host, own.String()) || strings.EqualFold(host, own.logged()) {
		return nil
	}
	return notPassed(http.StatusForbidden, netlog.RefusedOtherName, "it came to %s, and asks for the host %q", own.host, host)
}

// checkAllowed gives a notPassedOn when no line under allow lets the request through.
func (handler *entryHandler) checkAllowed(request *http.Request) error {
	path := pathOf(request)
	if !strings.HasPrefix(path, "/") {
		return notPassed(http.StatusForbidden, netlog.RefusedNotAllowed, "it must ask for a path, such as /v1/run, and not for a full address")
	}
	isOpen := !strings.ContainsAny(path, `%\`) && !strings.Contains(path, "//") && !hasAmbiguousPart(path) &&
		// Any other path would be sent on in another form than the one that is judged here.
		request.URL.EscapedPath() == path &&
		slices.ContainsFunc(handler.entry.Allow, func(line place.Request) bool { return lets(line, request.Method, path) })
	if !isOpen {
		return notPassed(http.StatusForbidden, netlog.RefusedNotAllowed, "the policy does not list %s %q under allow for %s",
			request.Method, path, handler.entry.Host)
	}
	return nil
}

// checkHeaderSize gives a notPassedOn when the request line and headers are too large for an address with a login.
func checkHeaderSize(request *http.Request) error {
	if size := headerSize(request); size > longestHeadersWithLogin {
		return notPassed(http.StatusRequestHeaderFieldsTooLarge, netlog.RefusedLargeHeaders,
			"its first line and headers take %d bytes, and can take at most %d to an address with a login, "+
				"since a server that refused them for their size would show how long the real key is", size, longestHeadersWithLogin)
	}
	return nil
}

// headerSize returns how many bytes the request line and headers of a request from a tent take, with their line ends.
// Some bytes that are never sent on, such as spaces around the value of a header, do not count.
func headerSize(request *http.Request) int {
	lineSize := func(name, value string) int { return len(name) + len(": ") + len(value) + len("\r\n") }
	size := len(request.Method) + len(" ") + len(request.RequestURI) + len(" ") + len(request.Proto) + len("\r\n")
	// The library takes these three out of the other headers.
	size += lineSize("Host", request.Host)
	for _, encoding := range request.TransferEncoding {
		size += lineSize("Transfer-Encoding", encoding)
	}
	for name := range request.Trailer {
		size += lineSize("Trailer", name)
	}
	for name, values := range request.Header {
		for _, value := range values {
			size += lineSize(name, value)
		}
	}
	return size
}

// lets reports whether a line under allow lets a request through with the method and path given.
func lets(line place.Request, method, path string) bool {
	return line.Method == method && slices.EqualFunc(strings.Split(line.Path, "/"), strings.Split(path, "/"),
		func(listed, asked string) bool { return listed == asked || listed == "*" && asked != "" })
}

// checkFalseKey returns what stands before the word with the tent's false key, in the one header where the key belongs.
// It gives a notPassedOn when the key is not there, or is also elsewhere.
func (handler *entryHandler) checkFalseKey(headers http.Header) (wordBefore string, err error) {
	keyHeader := handler.entry.Login.Header
	holdsKey := func(text string) bool { return strings.Contains(text, handler.falseKey) }
	for name, values := range headers {
		if name != keyHeader && slices.ContainsFunc(values, holdsKey) {
			return "", notPassed(http.StatusForbidden, netlog.RefusedLoginElsewhere,
				"the tent's login stands in the header %s, and may stand only in %s", name, keyHeader)
		}
	}
	values := headers[keyHeader]
	if len(values) == 1 {
		words := strings.Fields(values[0])
		switch {
		case len(words) == 1 && holdsKey(words[0]):
			return "", nil
		case len(words) == 2 && !holdsKey(words[0]) && holdsKey(words[1]):
			return words[0] + " ", nil
		}
	}
	return "", notPassed(http.StatusUnauthorized, netlog.RefusedWithoutLogin,
		"it needs the login that this tent was given, once in the header %s, with at most one word before it", keyHeader)
}

// setCookie is the header of an answer that asks the program to keep a text and send it back, which can be a login.
const setCookie = "Set-Cookie"

// withoutCookies is the writer of an answer that sets no cookies.
type withoutCookies struct {
	http.ResponseWriter
}

// WriteHeader implements http.ResponseWriter.
func (to withoutCookies) WriteHeader(code int) {
	to.Header().Del(setCookie)
	to.ResponseWriter.WriteHeader(code)
}

// Unwrap returns the writer that http.ResponseController looks for.
func (to withoutCookies) Unwrap() http.ResponseWriter {
	return to.ResponseWriter
}
