// judge.go finds the checkout that a command works in, and judges by the tent's list whether the guard may change it.

package door

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/Knatte18/tenter/internal/place"
	"github.com/Knatte18/tenter/internal/repo"
	"github.com/Knatte18/tenter/internal/safepath"
)

const (
	// gitName is the name that git is listed by.
	gitName = "git"
	// gitFileName is the name of the file or folder that makes a folder a checkout.
	gitFileName = ".git"
)

// newTentAdvice ends a refusal about something that has changed since the tent was started.
const newTentAdvice = "someone outside must look at it and start a new tent"

// findCheckout returns the checkout of the list that folder lies in, and the looked-up path of folder.
// It refuses one that the list does not let the agent change, and one that is no longer as the list says.
func findCheckout(list place.List, folder string) (repo.Checkout, string, error) {
	// What the agent asks about may be closed to it, so the answer is the same whether it is there or not.
	unknown := fmt.Errorf("%s lies in no repository that was there when this tent started", folder)
	// A .. or a link would let the answer tell whether the names before it are there.
	if !filepath.IsAbs(folder) || filepath.Clean(folder) != folder {
		return repo.Checkout{}, "", unknown
	}
	found, err := safepath.LookUp(folder)
	if err != nil || !found.Exists || found.Path != folder {
		return repo.Checkout{}, "", unknown
	}
	if around, isDecided := list.Decide(found.Path); !isDecided || !around.Kind.IsReadable() {
		return repo.Checkout{}, "", unknown
	}
	listed := place.Repository{}
	for _, one := range list.Repositories {
		if one.Folder != "" && place.Covers(one.Folder, found.Path) && len(one.Folder) > len(listed.Folder) {
			listed = one
		}
	}
	if listed.Folder == "" {
		return repo.Checkout{}, "", unknown
	}
	checkout := repo.Checkout{Folder: listed.Folder, GitFolder: listed.GitFolder, CommonFolder: listed.CommonFolder}
	if err := judgePlaces(list, listed); err != nil {
		return repo.Checkout{}, "", err
	}
	return checkout, found.Path, checkFolder(checkout, found.Path)
}

// judgePlaces refuses a checkout whose files the agent may not change, or whose git folder is not locked.
func judgePlaces(list place.List, listed place.Repository) error {
	top, _ := list.Decide(listed.Folder)
	if top.Kind != place.Write {
		reason := "no line of the policy opens it for writing"
		if listed.NarrowedByWrite {
			reason = "tenter run --write does not name it"
		} else if top.Decider != (place.Position{}) {
			reason = deciderText(top) + " decides"
		}
		return fmt.Errorf("%s is not open for writing in this tent: %s", listed.Folder, reason)
	}
	if gitFile, _ := list.Decide(filepath.Join(listed.Folder, gitFileName)); gitFile.Kind != place.Locked {
		return fmt.Errorf("%s is not locked in this tent, so the git guard does not use it", gitFile.Path)
	}
	for _, folder := range []string{listed.GitFolder, listed.CommonFolder} {
		around, isDecided := list.Decide(folder)
		switch {
		case !isDecided:
			return fmt.Errorf("the git folder %s is not open in this tent: no line of the policy opens it", folder)
		case !around.Kind.IsReadable():
			return fmt.Errorf("the git folder %s is not open in this tent: %s decides", folder, deciderText(around))
		case around.Kind == place.Write:
			return fmt.Errorf("the git folder %s is open for writing in this tent, so the git guard does not use it: %s decides",
				folder, deciderText(around))
		}
	}
	return nil
}

// checkFolder refuses a folder that lies in another repository than checkout, and a checkout that has changed.
func checkFolder(checkout repo.Checkout, folder string) error {
	for _, own := range []string{checkout.GitFolder, checkout.CommonFolder} {
		if place.Covers(checkout.Folder, own) && place.Covers(own, folder) {
			return fmt.Errorf("%s lies in a git folder", folder)
		}
	}
	for inner := folder; inner != checkout.Folder; inner = filepath.Dir(inner) {
		gitFile := filepath.Join(inner, gitFileName)
		if _, err := os.Lstat(gitFile); !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("%s was not known as a repository when this tent started: %s", gitFile, newTentAdvice)
		}
	}
	if now, isFound := repo.Around(folder); !isFound || now != checkout {
		return fmt.Errorf("the repository in %s is not the one that was there when this tent started: %s", checkout.Folder, newTentAdvice)
	}
	return nil
}

// deciderText names the line that decided a place, or tenter itself for a rule of its own.
func deciderText(decided place.Place) string {
	if decided.Decider == (place.Position{}) {
		return "tenter's own rule"
	}
	return fmt.Sprintf("%s:%d", decided.Decider.File, decided.Decider.Line)
}
