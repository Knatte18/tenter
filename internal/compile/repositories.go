// repositories.go finds the repositories in the open folders, and locks or opens those that worktrees belong to.

package compile

import (
	"path/filepath"
	"slices"
	"strings"

	"github.com/Knatte18/tenter/internal/place"
	"github.com/Knatte18/tenter/internal/repo"
)

// gitPack is the pack that opens the git folder of a repository outside the open folders.
const gitPack = "git"

// findRepositories fills in the checkouts that the names in c.gitPaths belong to.
// It adds the rules for the repositories of the worktrees among them.
func (c *compiler) findRepositories() error {
	decided, err := c.decide()
	if err != nil {
		return err
	}
	c.checkouts, c.commonFolders = nil, nil
	var gitFolders, others []string
	for _, path := range c.gitPaths {
		folder := filepath.Dir(path)
		around, _ := decided.nearest(path)
		isClosed := around.Kind == place.ClosedFolder || around.Kind == place.ClosedFile
		checkout, isFound := repo.Repository(folder)
		if !isFound {
			checkout, isFound = repo.Worktree(folder)
			isFound = isFound && c.useWorktree(checkout, isClosed, decided)
		}
		switch {
		case isClosed:
			// The tent cannot open the .git, so the folder is no checkout there.
		case !isFound:
			others = append(others, folder)
		default:
			c.checkouts = append(c.checkouts, checkout)
			gitFolders = append(gitFolders, checkout.GitFolder)
		}
	}
	for _, folder := range others {
		if checkout, isFound := repo.Submodule(folder, gitFolders); isFound {
			c.checkouts = append(c.checkouts, checkout)
		}
	}
	return nil
}

// useWorktree adds the rules for the repository that worktree belongs to.
// When isClosed, the worktree's .git is closed, and no repository outside the open folders is opened for it.
// It reports false when decided lets an agent make the folder that vouches for the worktree.
func (c *compiler) useWorktree(worktree repo.Checkout, isClosed bool, decided decisions) bool {
	common := worktree.CommonFolder
	around, isCovered := decided.nearest(common)
	if isCovered && around.Kind.IsReadable() && !c.outside[common] {
		if around.Kind != place.Locked {
			c.addFound(common, rule{level: locked})
		}
		c.addCommonFolder(common)
		return true
	}
	if vouching, _ := decided.nearest(worktree.GitFolder); vouching.Kind == place.Write {
		return false
	}
	c.addCommonFolder(common)
	hasPack := slices.ContainsFunc(c.input.Packs, func(pack Pack) bool { return pack.Name == gitPack })
	if isClosed || c.outside[common] || isCovered || !hasPack || c.refusedPlace(common) != "" {
		return true
	}
	c.outside[common] = true
	c.addFound(common, rule{level: read})
	c.list.Notes = append(c.list.Notes, "the worktree "+worktree.Folder+
		" belongs to a repository outside the folders the policy opens: the pack git opens "+common+" for reading")
	// The worktrees of a bare repository can lie in its folder, and no line opens the others.
	for _, folder := range repo.Checkouts(common) {
		other, isOpen := decided.nearest(folder)
		if place.Covers(common, folder) && folder != common && !(isOpen && other.Kind.IsReadable()) {
			c.addFound(folder, rule{level: closed})
		}
	}
	return true
}

// addCommonFolder records that a worktree belongs to the repository with the git folder common.
func (c *compiler) addCommonFolder(common string) {
	if !slices.Contains(c.commonFolders, common) {
		c.commonFolders = append(c.commonFolders, common)
	}
}

// guardRepositories keeps every line from opening something for writing in a repository that a worktree belongs to.
// A line without a * that does so is refused. The worktrees that lie in such a repository are not part of it.
func (c *compiler) guardRepositories() error {
	for _, common := range c.commonFolders {
		for _, path := range mapKeys(c.rules) {
			if !place.Covers(common, path) || isInWorktree(common, path) {
				continue
			}
			for i, r := range c.rules[path] {
				switch {
				case r.level != write:
				case path == common:
					c.addWarning(path + " is the git folder of a repository with worktrees, so it is locked, though " +
						positionText(r.from.Position) + " opens it for writing")
				case r.starred == "":
					return refuseAt(r.from.Position, path+" lies in "+common+
						", the git folder of a repository with worktrees, which nothing opens for writing")
				default:
					c.rules[path][i].level = locked
				}
			}
		}
	}
	return nil
}

// isInWorktree reports whether path lies in a worktree of the repository common that itself lies in common.
func isInWorktree(common, path string) bool {
	// A line can open a part of a worktree whose .git lies in no open folder, so the repository's own records count.
	return slices.ContainsFunc(repo.Checkouts(common), func(folder string) bool {
		if folder == common || !place.Covers(common, folder) || !place.Covers(folder, path) {
			return false
		}
		worktree, isReal := repo.Worktree(folder)
		return isReal && worktree.CommonFolder == common
	})
}

// listRepositories fills in the repositories of the list, sorted by folder.
// decided holds what the list opens, and widest what it would open when --write narrowed nothing.
func (c *compiler) listRepositories(decided, widest decisions) {
	for _, common := range c.commonFolders {
		isKnown := slices.ContainsFunc(c.checkouts, func(checkout repo.Checkout) bool { return checkout.GitFolder == common })
		around, isCovered := decided.nearest(common)
		if !isKnown && !c.outside[common] && isCovered && around.Kind.IsReadable() {
			c.checkouts = append(c.checkouts, repo.Checkout{GitFolder: common, CommonFolder: common})
		}
	}
	isWritable := func(in decisions, folder string) bool {
		around, _ := in.nearest(folder)
		return around.Kind == place.Write
	}
	for _, checkout := range c.checkouts {
		listed := place.Repository{Folder: checkout.Folder, GitFolder: checkout.GitFolder, CommonFolder: checkout.CommonFolder}
		listed.NarrowedByWrite = listed.Folder != "" && isWritable(widest, listed.Folder) && !isWritable(decided, listed.Folder)
		c.list.Repositories = append(c.list.Repositories, listed)
	}
	slices.SortFunc(c.list.Repositories, func(a, b place.Repository) int {
		return strings.Compare(a.Folder+"\x00"+a.GitFolder, b.Folder+"\x00"+b.GitFolder)
	})
}
