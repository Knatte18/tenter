//! Reads the full paths of the sockets that the kernel lists in `/proc/net/unix`.
//!
//! The kernel writes a socket's path as it is, so a path can hold a line break.
//! A later line of the shape that opens an entry opens an entry of its own, even where it stands inside a path,
//! so a path that holds such a line is split, as a search by pattern over the whole list would split it.

/// Returns each full path in the kernel's list of sockets once, sorted.
/// The content is `/proc/net/unix` as the kernel wrote it.
pub fn bound_paths(content: &[u8]) -> Vec<Vec<u8>> {
    let starts = entry_starts(content);
    let mut paths = Vec::new();
    for (index, &(_, path_at)) in starts.iter().enumerate() {
        let end = starts.get(index + 1).map_or(content.len(), |next| next.0);
        let path = content[path_at..end]
            .strip_suffix(b"\n")
            .unwrap_or(&content[path_at..end]);
        if path.starts_with(b"/") {
            paths.push(path.to_vec());
        }
    }
    paths.sort_unstable();
    paths.dedup();
    paths
}

/// Returns, for each line that opens an entry of the kernel's list, where the line begins and where its path begins.
fn entry_starts(content: &[u8]) -> Vec<(usize, usize)> {
    let mut starts = Vec::new();
    let mut offset = 0;
    while offset < content.len() {
        let rest = &content[offset..];
        let line = match rest.iter().position(|&byte| byte == b'\n') {
            Some(newline) => &rest[..newline],
            None => rest,
        };
        if let Some(path_at) = entry_prefix(line) {
            starts.push((offset, offset + path_at));
        }
        offset += line.len() + 1;
    }
    starts
}

/// Reports where a path begins when `line` opens an entry of the kernel's list, and returns `None` when it does not.
/// A line opens an entry when it holds the fields that stand before a path:
/// a lowercase-hex number and a colon, then four hexadecimal fields, a one-byte field and the inode.
/// The path begins after the space that follows the inode, or at the line's end when the inode ends the line.
fn entry_prefix(line: &[u8]) -> Option<usize> {
    let mut i = 0;
    while i < line.len() && is_lower_hex(line[i]) {
        i += 1;
    }
    if i == 0 || !line[i..].starts_with(b": ") {
        return None;
    }
    i += 2;
    for width in [8, 8, 8, 4] {
        if !is_upper_hex_run(&line[i..], width) {
            return None;
        }
        i += width;
        if line.get(i) != Some(&b' ') {
            return None;
        }
        i += 1;
    }
    if !is_upper_hex_run(&line[i..], 2) {
        return None;
    }
    i += 2;
    let before_spaces = i;
    while line.get(i) == Some(&b' ') {
        i += 1;
    }
    if i == before_spaces {
        return None;
    }
    let before_inode = i;
    while matches!(line.get(i), Some(b'0'..=b'9')) {
        i += 1;
    }
    if i == before_inode {
        return None;
    }
    match line.get(i) {
        None => Some(i),
        Some(b' ') => Some(i + 1),
        Some(_) => None,
    }
}

/// Reports whether the first `n` bytes of `text` are each a digit or an uppercase letter A to F.
fn is_upper_hex_run(text: &[u8], n: usize) -> bool {
    text.len() >= n
        && text[..n]
            .iter()
            .all(|&byte| byte.is_ascii_digit() || (b'A'..=b'F').contains(&byte))
}

/// Reports whether `byte` is a digit or a lowercase letter a to f.
fn is_lower_hex(byte: u8) -> bool {
    byte.is_ascii_digit() || (b'a'..=b'f').contains(&byte)
}

#[cfg(test)]
mod tests {
    use super::bound_paths;

    #[test]
    fn reads_full_paths_and_splits_a_path_that_holds_a_false_entry() {
        let entry = "0000000000000000: 00000002 00000000 00010000 0001 01 12345";
        // The second path holds a line break and then a line of an entry's shape, which opens an entry of its own.
        let content = format!(
            "Num ... Path\n\
             {entry} /run/alpha\n\
             {entry} /run/beta\n\
             {entry} /run/fake\n\
             {entry} relative\n\
             {entry} \n"
        );
        let paths = bound_paths(content.as_bytes());
        let found: Vec<&[u8]> = paths.iter().map(Vec::as_slice).collect();
        assert_eq!(
            found,
            [b"/run/alpha".as_slice(), b"/run/beta", b"/run/fake"]
        );
    }

    #[test]
    fn keeps_a_path_that_runs_over_several_lines_when_no_line_opens_an_entry() {
        let entry = "0000000000000000: 00000002 00000000 00010000 0001 01 12345";
        let content = format!("{entry} /run/two\nlines.sock\n");
        let paths = bound_paths(content.as_bytes());
        assert_eq!(paths, [b"/run/two\nlines.sock".to_vec()]);
    }
}
