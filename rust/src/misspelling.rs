//! Judges whether a word that is not known can be meant for one that is.

/// The most letters that a misspelt word may differ in from one that is suggested for it.
const MOST_WRONG_LETTERS: usize = 2;

/// Reports whether the word can be a misspelling or the beginning of the name.
pub fn is_near(word: &str, name: &str) -> bool {
    name.starts_with(word) || wrong_letters(word, name) <= MOST_WRONG_LETTERS
}

/// Returns how many letters must be put in, taken out or replaced to make one text of the other.
fn wrong_letters(from: &str, to: &str) -> usize {
    let to: Vec<char> = to.chars().collect();
    // Each number is how far what was read of `from` is from that many of the first letters of `to`.
    let mut distances: Vec<usize> = (0..=to.len()).collect();
    for (row, letter) in from.chars().enumerate() {
        let mut before = distances[0];
        distances[0] = row + 1;
        for (column, other) in to.iter().enumerate() {
            let replaced = before + usize::from(letter != *other);
            before = distances[column + 1];
            distances[column + 1] = replaced.min(before + 1).min(distances[column] + 1);
        }
    }
    distances[to.len()]
}
