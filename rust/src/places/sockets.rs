//! Reads the full paths of the sockets that the kernel lists in `/proc/net/unix`.

use std::collections::BTreeSet;

/// The most bytes that the path of a socket has.
const LONGEST_PATH: usize = 108;

/// What stands between the first number of an entry and the inode, where `X` is a digit or an uppercase letter A to F.
const FIELDS: &[u8] = b": XXXXXXXX XXXXXXXX XXXXXXXX XXXX XX ";

/// Returns each full path that the kernel's list of sockets can hold. The content is the list as the kernel wrote it.
///
/// The kernel writes a path as it is, so a path can hold a line that looks like the start of an entry.
/// Nothing tells such a line from a real entry, so the paths of both readings are returned.
pub fn bound_paths(content: &[u8]) -> BTreeSet<&[u8]> {
    let mut starts = Vec::new();
    let mut offset = 0;
    for line in content.split_inclusive(|&byte| byte == b'\n') {
        if let Some(path_at) = path_start(without_line_end(line)) {
            starts.push((offset, offset + path_at));
        }
        offset += line.len();
    }
    let mut paths = BTreeSet::new();
    for (index, &(_, path_at)) in starts.iter().enumerate() {
        if content.get(path_at) != Some(&b'/') {
            continue;
        }
        let later = starts[index + 1..].iter().map(|&(line_at, _)| line_at);
        paths.extend(
            later
                .chain([content.len()])
                .map(|end| without_line_end(&content[path_at..end]))
                .take_while(|path| path.len() <= LONGEST_PATH),
        );
    }
    paths
}

/// Returns where the path begins in a line that has the form of an entry, and `None` for any other line.
/// It is the end of the line when the entry has no path.
fn path_start(line: &[u8]) -> Option<usize> {
    let count = |from: usize, fits: fn(&u8) -> bool| {
        let rest = line[from..].iter();
        rest.take_while(|byte| fits(byte)).count()
    };
    let number = count(0, |byte| matches!(byte, b'0'..=b'9' | b'a'..=b'f'));
    let fields_end = number + FIELDS.len();
    let fields = line.get(number..fields_end)?;
    let is_entry = fields.iter().zip(FIELDS).all(|(byte, form)| match form {
        b'X' => matches!(byte, b'0'..=b'9' | b'A'..=b'F'),
        _ => byte == form,
    });
    // The inode is filled up with spaces in front.
    let inode_at = fields_end + count(fields_end, |&byte| byte == b' ');
    let inode_end = inode_at + count(inode_at, u8::is_ascii_digit);
    if number == 0 || !is_entry || inode_end == inode_at {
        return None;
    }
    match line.get(inode_end) {
        None => Some(inode_end),
        Some(b' ') => Some(inode_end + 1),
        Some(_) => None,
    }
}

/// Returns the text without the line break that ends it, if there is one.
fn without_line_end(text: &[u8]) -> &[u8] {
    text.strip_suffix(b"\n").unwrap_or(text)
}

#[cfg(test)]
mod tests {
    use super::bound_paths;

    #[test]
    fn reads_each_full_path_that_the_list_can_hold() {
        // An entry this long leaves no room for the next one in the path of a socket.
        let long = format!("/run/{}", "a".repeat(60));
        let entry = "0000000000000000: 00000002 00000000 00010000 0001 01";
        let content = format!(
            "Num       RefCount Protocol Flags    Type St Inode Path\n\
             {entry} 12345 {long}\n\
             {entry} 12345 {long}\n\
             {entry}     1 {long}/two\nlines\n\
             {entry} 12345 relative\n\
             {entry} 12345\n\
             {entry} 12345 /nine\n0: 000000021 00000000 00000000 0000 00 1 /entry\n\
             {entry} 12345 /no\n0: 0000000a 00000000 00000000 0000 00 1 /entry\n\
             {entry} 12345 /false\n0: 00000000 00000000 00000000 0000 00 1 /entry\n\
             0: 00000000 0000"
        );
        let want = [
            "/entry\n0: 00000000 0000".to_owned(),
            "/false".to_owned(),
            "/false\n0: 00000000 00000000 00000000 0000 00 1 /entry\n0: 00000000 0000".to_owned(),
            "/nine\n0: 000000021 00000000 00000000 0000 00 1 /entry".to_owned(),
            "/no\n0: 0000000a 00000000 00000000 0000 00 1 /entry".to_owned(),
            long.clone(),
            format!("{long}/two\nlines"),
        ];
        let paths = bound_paths(content.as_bytes());
        let found: Vec<&str> = paths
            .iter()
            .map(|path| str::from_utf8(path).unwrap())
            .collect();
        assert_eq!(found, want);
    }
}
