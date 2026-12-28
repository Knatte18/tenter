//! Keeps text from a list or a tent from controlling the terminal it is printed in.

/// Returns `text` with every byte that is not visible ASCII or a space written as `\x` and two digits.
/// A backslash is doubled, so that no text can look like an escape.
pub fn text(text: &[u8]) -> String {
    let mut escaped = String::with_capacity(text.len());
    for &byte in text {
        match byte {
            b'\\' => escaped.push_str(r"\\"),
            b' '..=b'~' => escaped.push(char::from(byte)),
            _ => escaped.push_str(&format!(r"\x{byte:02x}")),
        }
    }
    escaped
}
