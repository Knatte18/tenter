//! Lists where logins often lie in a home folder. It is the one list of them, and a new place goes in here.

use crate::list::is_covered;

/// The files and folders, as paths in the home folder.
const LOGIN_PLACES: [&str; 42] = [
    ".aws",
    ".azure",
    ".bash_history",
    ".cargo/credentials",
    ".cargo/credentials.toml",
    ".claude.json",
    ".claude/.credentials.json",
    ".codex/auth.json",
    ".config/Bitwarden",
    ".config/chromium",
    ".config/containers/auth.json",
    ".config/gcloud",
    ".config/gh",
    ".config/git/credentials",
    ".config/glab-cli",
    ".config/google-chrome",
    ".config/op",
    ".config/rclone",
    ".config/sops",
    ".docker/config.json",
    ".gem/credentials",
    ".git-credentials",
    ".gnupg",
    ".gradle/gradle.properties",
    ".kube",
    ".local/share/gem/credentials",
    ".local/share/keyrings",
    ".local/share/kwalletd",
    ".m2/settings-security.xml",
    ".m2/settings.xml",
    ".mozilla",
    ".my.cnf",
    ".netrc",
    ".npmrc",
    ".nuget/NuGet/NuGet.Config",
    ".password-store",
    ".pgpass",
    ".pypirc",
    ".ssh",
    ".terraform.d/credentials.tfrc.json",
    ".vault-token",
    ".zsh_history",
];

/// Returns the place in the list that the path in the home folder is or lies in.
pub fn login_place_around(path: &[u8]) -> Option<&'static str> {
    let mut places = LOGIN_PLACES.into_iter();
    places.find(|place| is_covered(path, place.as_bytes()))
}

/// Reports whether a place in the list lies below the path in the home folder.
pub fn has_login_place_below(path: &[u8]) -> bool {
    let mut places = LOGIN_PLACES.iter();
    places.any(|place| is_covered(place.as_bytes(), path))
}
