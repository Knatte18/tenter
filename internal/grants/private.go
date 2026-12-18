// private.go holds a grants file's private section and the private places a start mounts:
// the section's check, each place's path on the machine, the refusals of grants on a place,
// and the plan of the binds, directories and links each place takes.

package grants

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// The names of the private places, each the key of the private section that turns it on.
const (
	// PrivateTmp names the private /tmp.
	PrivateTmp = "tmp"
	// PrivateHome names the private home, at the home directory `~` expands to.
	PrivateHome = "home"
)

// tmpPath is the path the private /tmp is mounted at, before its links are resolved.
const tmpPath = "/tmp"

// PrivatePolicy is a grants file's private section: the private places a start mounts in its mount namespace.
// A place the section does not set is nil, and its paths keep what the grants reach.
type PrivatePolicy struct {
	// Tmp turns on the private /tmp.
	Tmp *PrivatePlacePolicy `yaml:"tmp"`
	// Home turns on the private home.
	Home *PrivatePlacePolicy `yaml:"home"`
}

// PrivatePlacePolicy is one place of a private section.
type PrivatePlacePolicy struct {
	// Access lists the access names the place's Landlock rule grants on its tmpfs, as a path grant's do.
	Access []string `yaml:"access"`
	// Size is the most the place's tmpfs holds as the file writes it: bytes with an optional binary suffix, such as 8GiB.
	// Empty leaves the kernel's default.
	Size string `yaml:"size"`
	// SizeBytes is Size in bytes, set when the grants file loads, or 0 where Size is empty.
	SizeBytes uint64 `yaml:"-"`
}

// placeSizeUnits maps each suffix a place's size takes to the bytes it stands for.
var placeSizeUnits = map[string]uint64{"KiB": 1 << 10, "MiB": 1 << 20, "GiB": 1 << 30, "TiB": 1 << 40}

// maxPlaceSize is the most bytes a place's size names, 16777215TiB.
// The kernel rounds a size up to whole pages, which wraps to 0, no bound, within a page of what 64 bits hold.
const maxPlaceSize = 16777215 << 40

// parsePlaceSize answers the bytes text names:
// a whole number above zero, optionally followed by KiB, MiB, GiB or TiB.
// It refuses any other text, and a size above 16777215TiB.
func parsePlaceSize(text string) (uint64, error) {
	refusal := errors.New("must be a whole number of bytes above zero, optionally followed by KiB, MiB, GiB or TiB, " +
		"and at most 16777215TiB")
	number, unit := text, uint64(1)
	for suffix, bytes := range placeSizeUnits {
		if trimmed, found := strings.CutSuffix(text, suffix); found {
			number, unit = trimmed, bytes
		}
	}
	count, err := strconv.ParseUint(number, 10, 64)
	if err != nil || count == 0 || count > maxPlaceSize/unit {
		return 0, refusal
	}
	return count * unit, nil
}

// PrivatePlace is a private place resolved on the machine.
type PrivatePlace struct {
	// Name is PrivateTmp or PrivateHome.
	Name string
	// Path is the place's path with every symbolic link resolved.
	Path string
	// Access is the mask of Landlock rights the place's rule grants.
	Access uint64
	// Size is the most bytes the place's tmpfs holds, or 0 for the kernel's default.
	Size uint64
}

// PrivateBind is a host path a start binds into a private place at its own path.
type PrivateBind struct {
	// Path is the path, with every symbolic link resolved.
	Path string
	// Dir reports whether Path is a directory.
	Dir bool
	// NoExec is set when no grant at or above Path gives exec, so every mount of the bind refuses an exec.
	NoExec bool
	// Made is set when the start makes the directory or empty file the bind sits on in the place's tmpfs.
	// Otherwise the path lies inside an earlier bind, which holds it.
	Made bool
}

// PrivateLink is a symbolic link a start makes in a private place, with its host link's target.
type PrivateLink struct {
	// Path is the link's path, every link before it resolved.
	Path string
	// Target is the target the host link holds.
	Target string
}

// PrivateMount is how a start mounts one private place in its mount namespace.
type PrivateMount struct {
	// Name is PrivateTmp or PrivateHome.
	Name string
	// Path is the place's path with every symbolic link resolved, where its tmpfs sits.
	Path string
	// Access is the mask of Landlock rights the place's rule grants.
	Access uint64
	// Size is the most bytes the place's tmpfs holds, or 0 for the kernel's default.
	Size uint64
	// Dirs are the directories the start makes in the tmpfs and pins, outermost first:
	// those on the way to a bind or a link, and the path of a private place mounted inside this one.
	Dirs []string
	// Binds are the binds into the place, outermost first.
	Binds []PrivateBind
	// Links are the links the start makes in the place, sorted by path.
	Links []PrivateLink
}

// Places answers the names of the places private sets, sorted.
func (private PrivatePolicy) Places() []string {
	var names []string
	if private.Home != nil {
		names = append(names, PrivateHome)
	}
	if private.Tmp != nil {
		names = append(names, PrivateTmp)
	}
	return names
}

// checkPrivate refuses a place of private with no access, and one naming an access a path grant does not take.
// It also refuses a size that does not parse, is zero or is too large, and sets each place's SizeBytes from its Size.
// The refusal reads as a predicate on the section's file, such as `sets private.tmp.access to no access; ...`.
func checkPrivate(private PrivatePolicy) error {
	for _, place := range []struct {
		name   string
		policy *PrivatePlacePolicy
	}{{PrivateHome, private.Home}, {PrivateTmp, private.Tmp}} {
		if place.policy == nil {
			continue
		}
		known := slices.Sorted(maps.Keys(grantAccess))
		if len(place.policy.Access) == 0 {
			return fmt.Errorf("sets private.%s.access to no access; must hold some of %s", place.name, known)
		}
		for _, access := range place.policy.Access {
			if _, found := grantAccess[access]; !found {
				return fmt.Errorf("lists %q under private.%s.access; must be one of %s", access, place.name, known)
			}
		}
		if place.policy.Size == "" {
			continue
		}
		size, err := parsePlaceSize(place.policy.Size)
		if err != nil {
			return fmt.Errorf("sets private.%s.size to %q; %w", place.name, place.policy.Size, err)
		}
		place.policy.SizeBytes = size
	}
	return nil
}

// ResolvePrivatePlaces answers the places private sets, resolved on this machine, outermost first.
// The private /tmp sits at /tmp, and the private home at home, the directory `~` expands to.
// Each place's path has its links resolved.
// It refuses a place that resolves to `/` or to no directory, and a home that resolves to /tmp's path with both set.
func ResolvePrivatePlaces(private PrivatePolicy, home string) ([]PrivatePlace, error) {
	var places []PrivatePlace
	for _, place := range []struct {
		name, path string
		policy     *PrivatePlacePolicy
	}{{PrivateTmp, tmpPath, private.Tmp}, {PrivateHome, home, private.Home}} {
		if place.policy == nil {
			continue
		}
		resolved, err := filepath.EvalSymlinks(place.path)
		if err == nil {
			var info fs.FileInfo
			if info, err = os.Stat(resolved); err == nil && !info.IsDir() {
				err = errors.New("it is no directory")
			}
		}
		if err != nil {
			return nil, fmt.Errorf("tenter: private.%s asks for a private place at %s, which resolves to no directory: %w",
				place.name, place.path, err)
		}
		if resolved == "/" {
			return nil, fmt.Errorf("tenter: private.%s asks for a private place at %s, which resolves to /, "+
				"and a private place never covers the whole file system", place.name, place.path)
		}
		places = append(places, PrivatePlace{
			Name: place.name, Path: resolved, Access: GrantAccess(place.policy.Access), Size: place.policy.SizeBytes,
		})
	}
	if len(places) == 2 && places[0].Path == places[1].Path {
		return nil, fmt.Errorf("tenter: private.home asks for a private home at %s, which resolves to %s, "+
			"the path of the private /tmp; way forward: set HOME to another directory, or drop one of the places",
			home, places[0].Path)
	}
	slices.SortFunc(places, func(a, b PrivatePlace) int { return strings.Compare(a.Path, b.Path) })
	return places, nil
}

// CheckPrivatePlaceGrants refuses a grant whose path is a private place's own path, as resolved holds it.
// A grant with except on a place's parent that leaves the place among its listed children is such a grant.
// It also refuses a grant of grantList with except whose path lies at or beneath a place.
// That path is taken as places expand it, with its links resolved.
// A grant whose path cannot be resolved grants nothing and is passed over.
// A grant with except at or beneath a place takes this refusal ahead of the one for a grant on the place's own path.
// It refuses a listed child of resolved that lies beneath a place as well.
// A place's tmpfs would cover each such grant's rule, or the children an except grant read on the host.
func CheckPrivatePlaceGrants(
	grantList map[string]Grant, places GrantPlaces, resolved []PathGrant, private []PrivatePlace,
) error {
	for _, place := range private {
		for _, name := range slices.Sorted(maps.Keys(grantList)) {
			grant := grantList[name]
			if len(grant.Except) == 0 {
				continue
			}
			path, err := ExpandGrantPath(grant.Path, places)
			if err != nil {
				return fmt.Errorf("tenter: the grant %s %w", name, err)
			}
			if path, err = resolveExistingLinks(path); err != nil {
				continue
			}
			if liesAtOrBeneath(path, place.Path) {
				return exceptBeneathPlaceRefusal(name, place)
			}
		}
		for _, grant := range resolved {
			switch {
			case grant.Path == place.Path && grant.Listed:
				return fmt.Errorf("tenter: the grant %s sets except on %s and leaves the private place %s among "+
					"its listed children, whose rule the place's tmpfs would cover; way forward: add %s to its except",
					grant.Name, filepath.Dir(place.Path), place.Path, filepath.Base(place.Path))
			case grant.Path == place.Path:
				return fmt.Errorf("tenter: the grant %s resolves to %s, the path of the private place private.%s, "+
					"which the place's own access covers; way forward: grant a path beneath it, or set the place's access",
					grant.Name, place.Path, place.Name)
			case grant.Listed && liesAtOrBeneath(grant.Path, place.Path):
				return exceptBeneathPlaceRefusal(grant.Name, place)
			}
		}
	}
	return nil
}

// exceptBeneathPlaceRefusal answers the refusal of the grant name, which sets except at or beneath place.
func exceptBeneathPlaceRefusal(name string, place PrivatePlace) error {
	return fmt.Errorf("tenter: the grant %s sets except at or beneath the private place %s, "+
		"whose tmpfs holds none of the children it lists on the host; way forward: name each child in a grant of its own",
		name, place.Path)
}

// innermostPlace answers the place of private that path lies strictly beneath, the innermost of them.
func innermostPlace(path string, private []PrivatePlace) (PrivatePlace, bool) {
	var found PrivatePlace
	inside := false
	for _, place := range private {
		if path != place.Path && liesAtOrBeneath(path, place.Path) && (!inside || len(place.Path) > len(found.Path)) {
			found, inside = place, true
		}
	}
	return found, inside
}

// dropsForbiddenElement reports whether a start keeps no watch on element, a forbidden element, under private.
// It does where element lies in the tmpfs of a private place, beneath no bind of it:
// a name made there in the start never reaches the host.
// The binds are the grants of resolved, the read-only mounts and the paths of readable.
func dropsForbiddenElement(
	element string, private []PrivatePlace, resolved []PathGrant, mounts []ReadOnlyMount, readable []string,
) bool {
	place, inside := innermostPlace(element, private)
	if !inside {
		return false
	}
	ancestor := filepath.Dir(element)
	beneathBind := func(path string) bool {
		return path != place.Path && liesAtOrBeneath(path, place.Path) && liesAtOrBeneath(ancestor, path)
	}
	for _, grant := range resolved {
		if beneathBind(grant.Path) {
			return false
		}
	}
	for _, mount := range mounts {
		if beneathBind(mount.Path) {
			return false
		}
	}
	return !slices.ContainsFunc(readable, beneathBind)
}

// PlanPrivateMounts answers how a start mounts each place of private, outermost first.
// Each place binds from the host, at its own path, each grant of resolved that lies beneath it.
// It also binds each path of mounts and of readable, the read-only paths, that lies beneath it and beneath no such grant.
// A path beneath two places is bound into the inner one alone.
// A bind takes noexec where no grant of resolved at or above its path gives exec.
// Each link that a path of named passes through, lying beneath a place and beneath no bind of it, is made there.
// The directories on the way to each bind and link are made, and so is an inner place's path beneath no bind.
// It fails where a link's target cannot be read, or a read-only path's type cannot.
func PlanPrivateMounts(
	private []PrivatePlace, resolved []PathGrant, mounts []ReadOnlyMount, readable, named []string,
) ([]PrivateMount, error) {
	if len(private) == 0 {
		return nil, nil
	}
	placeIndex := func(path string) int {
		place, _ := innermostPlace(path, private)
		return slices.IndexFunc(private, func(candidate PrivatePlace) bool { return candidate.Path == place.Path })
	}
	binds := map[string]*PrivateBind{}
	for _, grant := range resolved {
		if _, inside := innermostPlace(grant.Path, private); inside {
			binds[grant.Path] = &PrivateBind{Path: grant.Path, Dir: grant.Dir}
		}
	}
	grantBinds := slices.Collect(maps.Keys(binds))
	readOnly := slices.Clone(readable)
	for _, mount := range mounts {
		readOnly = append(readOnly, mount.Path)
	}
	for _, path := range readOnly {
		_, inside := innermostPlace(path, private)
		// A grant bound into an outer place holds no path that an inner place's tmpfs covers.
		underGrant := slices.ContainsFunc(grantBinds, func(bound string) bool {
			return liesAtOrBeneath(path, bound) && placeIndex(bound) == placeIndex(path)
		})
		if !inside || underGrant || binds[path] != nil {
			continue
		}
		info, err := os.Lstat(path)
		if err != nil {
			return nil, fmt.Errorf("tenter: find the type of the read-only path %s, which a private place binds: %w", path, err)
		}
		binds[path] = &PrivateBind{Path: path, Dir: info.IsDir()}
	}
	planned := make([]PrivateMount, len(private))
	for i, place := range private {
		planned[i] = PrivateMount{Name: place.Name, Path: place.Path, Access: place.Access, Size: place.Size}
	}
	for _, path := range slices.Sorted(maps.Keys(binds)) {
		bind := binds[path]
		bind.NoExec = !slices.ContainsFunc(resolved, func(grant PathGrant) bool {
			return grant.Executes() && liesAtOrBeneath(path, grant.Path)
		})
		mount := &planned[placeIndex(path)]
		bind.Made = !slices.ContainsFunc(mount.Binds, func(outer PrivateBind) bool { return liesAtOrBeneath(path, outer.Path) })
		mount.Binds = append(mount.Binds, *bind)
	}
	beneathBind := func(mount PrivateMount, path string) bool {
		return slices.ContainsFunc(mount.Binds, func(bind PrivateBind) bool { return liesAtOrBeneath(path, bind.Path) })
	}
	made := make([]map[string]bool, len(planned))
	for i := range made {
		made[i] = map[string]bool{}
	}
	makeWayTo := func(i int, path string) {
		for dir := filepath.Dir(path); dir != planned[i].Path; dir = filepath.Dir(dir) {
			made[i][dir] = true
		}
	}
	links := map[string]PrivateLink{}
	for _, path := range named {
		// A path that does not exist still answers the links met before its missing name.
		resolution, _ := resolveLinks(path)
		for _, link := range resolution.links {
			if _, inside := innermostPlace(link.path, private); !inside || links[link.path].Path != "" {
				continue
			}
			if beneathBind(planned[placeIndex(link.path)], link.path) {
				continue
			}
			target, err := os.Readlink(link.path)
			if err != nil {
				return nil, fmt.Errorf("tenter: read the link %s, which a private place holds: %w", link.path, err)
			}
			links[link.path] = PrivateLink{Path: link.path, Target: target}
		}
	}
	for _, path := range slices.Sorted(maps.Keys(links)) {
		i := placeIndex(path)
		planned[i].Links = append(planned[i].Links, links[path])
		makeWayTo(i, path)
	}
	for i, mount := range planned {
		for _, bind := range mount.Binds {
			if bind.Made {
				makeWayTo(i, bind.Path)
			}
		}
		if _, inside := innermostPlace(mount.Path, private); inside {
			outer := placeIndex(mount.Path)
			if !beneathBind(planned[outer], mount.Path) {
				made[outer][mount.Path] = true
				makeWayTo(outer, mount.Path)
			}
		}
	}
	for i := range planned {
		planned[i].Dirs = slices.Sorted(maps.Keys(made[i]))
	}
	return planned, nil
}

// LiesInPrivatePlaceAlone answers the path of the place of planned whose tmpfs holds dir beneath no bind.
// dir is a path with every symbolic link resolved.
// It reports false where dir lies in no place, or inside one of the innermost place's binds.
func LiesInPrivatePlaceAlone(dir string, planned []PrivateMount) (string, bool) {
	var inner *PrivateMount
	for i, mount := range planned {
		if liesAtOrBeneath(dir, mount.Path) && (inner == nil || len(mount.Path) > len(inner.Path)) {
			inner = &planned[i]
		}
	}
	if inner == nil {
		return "", false
	}
	if slices.ContainsFunc(inner.Binds, func(bind PrivateBind) bool { return liesAtOrBeneath(dir, bind.Path) }) {
		return "", false
	}
	return inner.Path, true
}
