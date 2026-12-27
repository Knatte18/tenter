// Package compile turns the lines of a policy and its packs into the finished list of one tent.
// It weighs the lines against each other, looks up every path, and finds the names that are locked or closed.
// It finds the repositories in the open folders, and refuses links and second names that would let an agent past a line.
// It also finds the protected names that came into being since a list was made, and each .git that a tent can see.
// It reads the disk and changes nothing on it.
package compile

import (
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Knatte18/tenter/internal/place"
	"github.com/Knatte18/tenter/internal/policy"
	"github.com/Knatte18/tenter/internal/repo"
	"github.com/Knatte18/tenter/internal/safepath"
)

// Pack is a pack in use.
type Pack struct {
	Name string
	policy.Lines
	// Uncopied holds the ready-made files of a pack that has no copy in TenterFolder, and is nil for any other.
	Uncopied fs.FS
}

// Input is what a finished list is made from.
type Input struct {
	Policy policy.Policy
	Packs  []Pack

	// ProjectFolder is the looked-up path of the folder that relative lines start in.
	ProjectFolder string
	// TenterFolder is the looked-up path of the camp's own _tenter.
	TenterFolder string
	// RuntimeFolder is the full path of tenter's folder in /run/user/<number>.
	RuntimeFolder string
	// StartFolder is the looked-up path of the folder the tent is started in.
	StartFolder string
	// Home is the full path of the home folder.
	Home string
	// User is the name of the user.
	User string
	// Variable returns the value that an environment variable has outside, and whether it is set.
	Variable func(name string) (string, bool)

	// OnlyWrite holds the folders given with --write, as full paths. When it is empty, nothing is narrowed.
	OnlyWrite []string
	// OwnPrograms holds the full paths of the programs that tenter itself starts outside the tents.
	OwnPrograms []string
	// FalseKey is what the tent gets in place of every real key. It may be empty when no tent is made.
	FalseKey string
	// Used is called with each ready-made file that is put in: its path in TenterFolder, and its content as it lies there.
	// It may be nil.
	Used func(path string, content []byte)
}

// source is the line that a rule comes from.
type source struct {
	place.Position
	inPolicy bool
}

// level is what a rule does with its path. Of two rules for one path, the one with the highest level wins.
type level int

const (
	// readUnlessOpen opens a path for reading only when nothing around it does so already.
	readUnlessOpen level = iota
	write
	read
	// sockets wins over read, which says nothing about sockets.
	sockets
	locked
	closed
	putIn
)

// rule is what one line, or tenter itself, says about one path.
type rule struct {
	level level
	from  source
	// starred is the path that the first * of the line, or its bare name, matched, and empty for any other line.
	starred string
	// named is the path that the line led to before its last link was followed.
	named string
	// links are the links of a line with a *, which are in the tent only when the rule stays.
	links []safepath.Link
	// throughLink is true when a line under exclude reaches the path only through a link.
	throughLink bool
	// content is what a file put in holds.
	content []byte
}

// heldLine is a line under read, sockets or exclude with paths that are missing.
type heldLine struct {
	line policy.PathLine
	from source
	// missing holds the missing paths that the line names.
	missing []hit
	// isUsed is true when the line covers a path that exists or is closed by making it.
	isUsed bool
}

// bareName is a line that covers every file and folder of a name.
type bareName struct {
	pattern    string
	onlyFolder bool
	level      level
	line       policy.PathLine
	from       source
	matched    bool
}

// missingFolder is a missing folder under exclude, which is made when it lies in a folder the agent can write in.
type missingFolder struct {
	path string
	line policy.PathLine
	rule rule
}

// compiler gathers what the lines say on the way to the finished list.
type compiler struct {
	input     Input
	startName string
	// outsidePath holds the folders of PATH outside.
	// Once addCommands has run, those that a line under exclude covers stand after the others, and those with scripts last.
	outsidePath []string
	// runtimeFolder is the looked-up path of tenter's folder in /run/user/<number>.
	runtimeFolder string

	// rules holds the rules for each looked-up path.
	rules         map[string][]rule
	names         []bareName
	links         map[string]place.Place
	usedLinks     []usedLink
	excludedLinks []excludedLink
	written       []writtenPath
	scripts       []string
	held          []heldLine
	logins        []loginFile
	// missingHits and starredLines hold what the lines that open something say beyond their rules.
	missingHits   []missingHit
	starredLines  []starredLine
	missing       []missingFolder
	foldersToMake []place.Folder
	programs      map[string]foundProgram
	list          place.List

	// found holds the rules that the rounds of the search have added for links and repositories.
	found map[string][]rule
	// hasNewRule is true when the round of the search that goes on has added to found.
	hasNewRule bool
	// outside holds the git folders outside the open folders that the pack git opens.
	outside map[string]bool

	// These are filled in anew by each round of the search.

	searched map[string]bool
	// gitPaths holds each .git in the open folders.
	gitPaths []string
	// linkedNames holds each link that has the place of a protected name.
	linkedNames []string
	checkouts   []repo.Checkout
	// commonFolders holds the git folder of each repository that a worktree among checkouts belongs to.
	commonFolders []string
}

// Compile returns the finished list of a tent.
// A line that breaks a rule is refused with a policy.LineError.
func Compile(input Input) (place.List, error) {
	outside, _ := input.Variable("PATH")
	c := &compiler{
		input:       input,
		startName:   folderAsName(input.StartFolder),
		outsidePath: safepath.FullFolders(outside),
		rules:       map[string][]rule{},
		links:       map[string]place.Place{},
		programs:    map[string]foundProgram{},
		found:       map[string][]rule{},
		outside:     map[string]bool{},
		list: place.List{StartFolder: input.StartFolder, ProjectFolder: input.ProjectFolder,
			Logins: Logins(input.Policy, input.Packs), Home: input.Home, OutsidePath: outside},
	}
	if err := c.gatherRules(); err != nil {
		return place.List{}, err
	}

	widest, err := c.decide()
	if err != nil {
		return place.List{}, err
	}
	checks := []func(decisions) error{c.checkOwnPrograms, c.checkLinks, c.checkSecondNames}
	for _, check := range checks {
		if err := check(widest); err != nil {
			return place.List{}, err
		}
	}
	c.list.Widest = c.widestPlaces(widest)
	if err := c.checkRenewals(); err != nil {
		return place.List{}, err
	}
	c.settleMissingFolders(widest)
	for _, path := range mapKeys(c.rules) {
		if _, byPolicy := c.opens(path); byPolicy {
			c.list.PolicyFolders = append(c.list.PolicyFolders, path)
		}
	}
	if err := c.narrow(widest); err != nil {
		return place.List{}, err
	}
	final, err := c.decide()
	if err != nil {
		return place.List{}, err
	}
	c.list.Places = c.places(final)
	c.skipSocketsOfLockedFolders()
	c.list.FoldersToMake = c.foldersToMake
	c.listRepositories(final, widest)
	c.addLinkWarnings(final)
	c.settlePrograms()
	c.list.Environment, err = c.environment()
	return c.list, err
}

// widestPlaces returns the places that make a difference in decided, without links and without what files put in hold.
func (c *compiler) widestPlaces(decided decisions) []place.Place {
	places := slices.DeleteFunc(c.places(decided), func(p place.Place) bool { return p.Kind == place.Link })
	for i := range places {
		places[i].Content = nil
	}
	return places
}

// gatherRules adds every rule but those for the missing folders under exclude.
func (c *compiler) gatherRules() error {
	if err := c.addOwnFolders(); err != nil {
		return err
	}
	if err := c.addNetwork(); err != nil {
		return err
	}
	if err := c.addLines(c.input.Policy.Lines, true); err != nil {
		return err
	}
	for _, pack := range c.input.Packs {
		if err := c.addLines(pack.Lines, false); err != nil {
			return err
		}
	}
	c.settleHeldLines()
	steps := []func() error{
		// The search drops lines with a * in closed folders, and adds rules for repositories, so the logins are checked twice.
		c.addCommands, c.checkLogins, c.checkProtectedWrites, c.search, c.checkLogins, c.guardRepositories, c.addFiles,
	}
	for _, step := range steps {
		if err := step(); err != nil {
			return err
		}
	}
	c.skipUnmatchedNames()
	return nil
}

// skipSocketsOfLockedFolders records the lines under sockets that a lock leaves with no socket to open.
// The places of the list must be set. A rule that a * matched is not recorded.
func (c *compiler) skipSocketsOfLockedFolders() {
	for _, path := range mapKeys(c.rules) {
		if c.strongest(path).level != locked || c.list.OpensSockets(path) {
			continue
		}
		for _, r := range c.rules[path] {
			if r.level == sockets && r.starred == "" {
				c.skip(r.from, "sockets", path, "tenter locks this folder, so the line opens no socket in it")
			}
		}
	}
}

// addOwnFolders adds the rules for the camp's own _tenter and for tenter's runtime folder.
func (c *compiler) addOwnFolders() error {
	// It counts as opened by the policy, so that a bare name under exclude can close it wherever it lies.
	c.addRule(c.input.TenterFolder, rule{level: locked, from: source{inPolicy: true}})
	runtime, err := safepath.LookUp(c.input.RuntimeFolder)
	if err != nil {
		return err
	}
	c.runtimeFolder = runtime.Path
	if runtime.Exists {
		c.addRule(runtime.Path, rule{level: closed})
	}
	return nil
}

// addLines adds the files and folders that one policy or pack opens and closes.
func (c *compiler) addLines(lines policy.Lines, inPolicy bool) error {
	for _, line := range slices.Concat(lines.Write, lines.Read, lines.Sockets, lines.Exclude, lines.Scripts) {
		if err := c.addPathLine(line, inPolicy); err != nil {
			return err
		}
	}
	return nil
}

// addRule adds a rule for a looked-up path.
func (c *compiler) addRule(path string, added rule) {
	c.rules[path] = append(c.rules[path], added)
}

// addLinks puts the links that a line led through in the tent.
func (c *compiler) addLinks(links []safepath.Link, from source) {
	for _, link := range links {
		c.usedLinks = append(c.usedLinks, usedLink{link: link, from: from})
		if _, known := c.links[link.Path]; !known {
			c.links[link.Path] = place.Place{Path: link.Path, Kind: place.Link, Decider: from.Position, Target: link.Target}
		}
	}
}

// skip records that a line, or a name in one, opens and closes nothing.
func (c *compiler) skip(from source, key, text, reason string) {
	c.list.Skipped = append(c.list.Skipped,
		place.Skipped{Position: from.Position, InPolicy: from.inPolicy, Key: key, Text: text, Reason: reason})
}

// skipUnmatchedNames records the bare names that no file or folder has.
func (c *compiler) skipUnmatchedNames() {
	for _, name := range c.names {
		if !name.matched {
			c.skip(name.from, name.line.Key, name.line.Text, "nothing in the folders the policy opens has this name")
		}
	}
}

// settleHeldLines adds the rules for the missing paths that come into being when the folders to make are made.
// It skips the lines that are left without a use.
func (c *compiler) settleHeldLines() {
	for _, held := range c.held {
		isUsed := held.isUsed
		for _, h := range held.missing {
			if !c.isToBeMade(h.Path) {
				continue
			}
			added := c.ruleFor(held.line, held.from, h)
			if held.line.Key != "exclude" {
				c.keepLinks(h, &added)
			}
			c.addRule(h.Path, added)
			isUsed = true
		}
		if !isUsed {
			c.skip(held.from, held.line.Key, held.line.Text, unusedReason)
		}
	}
}

// isToBeMade reports whether path comes into being when the folders to make are made.
func (c *compiler) isToBeMade(path string) bool {
	return slices.ContainsFunc(c.foldersToMake, func(folder place.Folder) bool { return place.Covers(path, folder.Path) })
}

// settleMissingFolders closes the missing folders under exclude that must be made, and skips the others.
// One must be made when decided opens the folder around it for writing.
func (c *compiler) settleMissingFolders(decided decisions) {
	for _, folder := range c.missing {
		if around, found := decided.nearest(folder.path); !found || around.Kind != place.Write {
			c.skip(folder.rule.from, folder.line.Key, folder.line.Text, folder.path+" does not exist")
			continue
		}
		c.addRule(folder.path, folder.rule)
		c.makeFolder(folder.path, folder.rule.from)
	}
}

// narrow leaves only the folders given with --write open for writing, of all that the policy opens for it in decided.
// What a pack opens for writing stays so.
func (c *compiler) narrow(decided decisions) error {
	if len(c.input.OnlyWrite) == 0 {
		return nil
	}
	deciders := map[string]source{}
	for _, folder := range c.input.OnlyWrite {
		found, err := safepath.LookUp(folder)
		if err != nil {
			return fmt.Errorf("--write %s cannot be used: %w", folder, err)
		}
		if !found.Exists {
			return fmt.Errorf("--write %s cannot be used: it does not exist", folder)
		}
		decider, opened := decided.policyWriteAround(found.Path)
		if !opened {
			return fmt.Errorf("--write %s cannot be used: the policy does not open it for writing", folder)
		}
		deciders[found.Path] = decider
	}

	named := mapKeys(deciders)
	for path, rules := range c.rules {
		if slices.ContainsFunc(named, func(folder string) bool { return place.Covers(folder, path) }) {
			continue
		}
		byPack := c.isOpenedByPack(decided, path)
		kept := rules[:0]
		for _, r := range rules {
			if r.level == write && r.from.inPolicy {
				if byPack {
					continue
				}
				r.level = read
			}
			kept = append(kept, r)
		}
		if len(kept) == 0 {
			delete(c.rules, path)
		} else {
			c.rules[path] = kept
		}
	}
	for path, decider := range deciders {
		c.addRule(path, rule{level: write, from: decider})
	}
	return nil
}

// isOpenedByPack reports whether a pack opens for writing path, or a folder around it that decided opens for writing.
func (c *compiler) isOpenedByPack(decided decisions, path string) bool {
	isPackWrite := func(r rule) bool { return r.level == write && !r.from.inPolicy }
	for !slices.ContainsFunc(c.rules[path], isPackWrite) {
		if path == "/" {
			return false
		}
		around, found := decided.nearest(filepath.Dir(path))
		if !found || around.Kind != place.Write {
			return false
		}
		path = around.Path
	}
	return true
}

// makeFolder records that the folder at path must be made before the tent is.
func (c *compiler) makeFolder(path string, from source) {
	if !slices.ContainsFunc(c.foldersToMake, func(folder place.Folder) bool { return folder.Path == path }) {
		c.foldersToMake = append(c.foldersToMake, place.Folder{Path: path, Decider: from.Position})
	}
}

// positionText names the line at position, or tenter itself for a rule of its own.
func positionText(position place.Position) string {
	if position == (place.Position{}) {
		return "a rule of tenter's own"
	}
	return fmt.Sprintf("%s:%d", position.File, position.Line)
}

// refuseAt refuses the line at position, or gives the reason alone for a rule of tenter's own.
func refuseAt(position place.Position, reason string) error {
	if position == (place.Position{}) {
		return errors.New(reason)
	}
	return policy.Position(position).Refuse(reason)
}

// namesOf returns the names that a path consists of.
func namesOf(path string) []string {
	return strings.FieldsFunc(path, func(character rune) bool { return character == '/' })
}
