// Package realclaude holds the tests that start the real Claude in a real tent and give it small, ordinary work.
// They use the internet and the user's own login, so they are built only with the tag realclaude:
//
//	go test -tags realclaude -timeout 20m ./internal/realclaude
package realclaude
