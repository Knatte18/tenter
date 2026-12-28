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

/// Returns the bytes that a text which is safe to print stands for.
/// A backslash that begins no escape stands for itself.
pub fn original(escaped: &str) -> Vec<u8> {
    let mut bytes = Vec::with_capacity(escaped.len());
    let mut rest = escaped.as_bytes();
    while let Some((&first, after)) = rest.split_first() {
        let (byte, taken) = match (first, after) {
            (b'\\', [b'\\', ..]) => (b'\\', 1),
            (b'\\', [b'x', high, low, ..]) => match (digit(*high), digit(*low)) {
                (Some(high), Some(low)) => (high << 4 | low, 3),
                _ => (first, 0),
            },
            _ => (first, 0),
        };
        bytes.push(byte);
        rest = &after[taken..];
    }
    bytes
}

/// Returns the value of a hexadecimal digit, and nothing for any other byte.
fn digit(byte: u8) -> Option<u8> {
    let value = char::from(byte).to_digit(16)?;
    u8::try_from(value).ok()
}
