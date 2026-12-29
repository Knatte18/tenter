//! Compares the system call filters with the agreed ones, and runs them on single calls, as the kernel would.

use base64::Engine;
use base64::engine::general_purpose::STANDARD;
use serde_json::json;
use tenter_tent::filter::{Made, to_bytes, without_processes};

/// The filter of a tent, in base64.
const ORDINARY: &str = include_str!("../../internal/handover/testdata/filter.base64");

/// The filter that every git in a room runs under, in base64.
const WITHOUT_PROCESSES: &str =
    include_str!("../../internal/handover/testdata/order-filter.base64");

const ALLOWED: u32 = 0x7fff_0000;
const REFUSED: u32 = 0x0005_0001;
const IS_MISSING: u32 = 0x0005_0026;
const KILLED: u32 = 0x8000_0000;

const AMD64: u32 = 0xc000_003e;
const I386: u32 = 0x4000_0003;

/// Returns the kind of tent that the word in a list stands for.
fn made(word: &str) -> Made {
    serde_json::from_value(json!(word)).unwrap()
}

/// Returns the answer of the filter to a call with the first two arguments given.
fn judge(filter: &[u8], processor: u32, call: u32, arguments: [u64; 2]) -> u32 {
    let mut judged = [0; 64];
    judged[..4].copy_from_slice(&call.to_le_bytes());
    judged[4..8].copy_from_slice(&processor.to_le_bytes());
    judged[16..24].copy_from_slice(&arguments[0].to_le_bytes());
    judged[24..32].copy_from_slice(&arguments[1].to_le_bytes());
    let number = |bytes: &[u8]| u32::from_le_bytes(bytes.try_into().unwrap());
    let (mut loaded, mut at) = (0, 0);
    loop {
        let step = &filter[at..at + 8];
        let value = number(&step[4..]);
        let is_true = match u16::from_le_bytes([step[0], step[1]]) {
            0x20 => {
                let from = usize::try_from(value).unwrap();
                loaded = number(&judged[from..from + 4]);
                at += 8;
                continue;
            }
            0x06 => return value,
            0x15 => loaded == value,
            0x35 => loaded >= value,
            0x45 => loaded & value != 0,
            code => panic!("unknown step {code:#x}"),
        };
        let skipped = if is_true { step[2] } else { step[3] };
        at += 8 * (1 + usize::from(skipped));
    }
}

#[test]
fn each_kind_of_tent_gets_the_agreed_filter() {
    let cases = [
        ("a tent", made("tent").filter(), ORDINARY),
        (
            "the room for the command",
            made("room-for-the-command").filter(),
            WITHOUT_PROCESSES,
        ),
        (
            "the room for questions",
            made("room-for-questions").filter(),
            ORDINARY,
        ),
        ("each order", without_processes(), WITHOUT_PROCESSES),
    ];
    for (name, filter, agreed) in cases {
        assert_eq!(
            STANDARD.encode(to_bytes(&filter)),
            agreed.trim_end(),
            "{name}"
        );
    }
}

#[test]
fn a_filter_refuses_what_can_harm_the_tent() {
    let (ordinary, strict) = (
        to_bytes(&made("tent").filter()),
        to_bytes(&without_processes()),
    );
    let always = [
        103, 153, 155, 163, 164, 165, 166, 167, 168, 169, 172, 173, 175, 176, 179, 212, 227, 246,
        248, 249, 250, 298, 304, 308, 313, 320, 321, 323, 425, 426, 427, 428, 429, 430, 431, 432,
        433, 442, 443,
    ];
    for call in always {
        for filter in [&ordinary, &strict] {
            assert_eq!(judge(filter, AMD64, call, [0, 0]), REFUSED, "call {call}");
        }
    }

    #[rustfmt::skip]
    let cases = [
        ("read", AMD64, 0, [0, 0], ALLOWED),
        ("the last call before x32", AMD64, 0x3fff_ffff, [0, 0], ALLOWED),
        ("x32", AMD64, 0x4000_0000, [0, 0], REFUSED),
        ("i386", I386, 20, [0, 0], KILLED),
        ("clone3", AMD64, 435, [0, 0], IS_MISSING),
        ("clone for a thread", AMD64, 56, [0x3d_0f00, 0], ALLOWED),
        ("clone with a user namespace", AMD64, 56, [0x1000_0011, 0], REFUSED),
        ("clone with a mount namespace", AMD64, 56, [0x0002_0011, 0], REFUSED),
        ("unshare of open files", AMD64, 272, [0x400, 0], ALLOWED),
        ("unshare with a time namespace", AMD64, 272, [0x80, 0], REFUSED),
        ("unshare with a network namespace", AMD64, 272, [0x4000_0000, 0], REFUSED),
        ("ioctl for the size of a terminal", AMD64, 16, [0, 0x5413], ALLOWED),
        ("ioctl TIOCSTI", AMD64, 16, [0, 0x5412], REFUSED),
        ("ioctl TIOCSTI with a high half", AMD64, 16, [0, 0x1_0000_5412], REFUSED),
        ("ioctl TIOCLINUX", AMD64, 16, [0, 0x541c], REFUSED),
        ("socket with a file", AMD64, 41, [1, 0], ALLOWED),
        ("socket for IPv4", AMD64, 41, [2, 0], ALLOWED),
        ("socket for IPv6", AMD64, 41, [10, 0], ALLOWED),
        ("socket to the kernel", AMD64, 41, [16, 0], ALLOWED),
        ("socket for encryption", AMD64, 41, [38, 0], REFUSED),
        ("socket to a virtual machine", AMD64, 41, [40, 0], REFUSED),
        ("personality as a question", AMD64, 135, [0xffff_ffff, 0], ALLOWED),
        ("personality of the ordinary kind", AMD64, 135, [0, 0], ALLOWED),
        ("personality with a new value", AMD64, 135, [0x4_0000, 0], REFUSED),
    ];
    for (name, processor, call, arguments, want) in cases {
        for filter in [&ordinary, &strict] {
            assert_eq!(judge(filter, processor, call, arguments), want, "{name}");
        }
    }

    let making = [
        ("fork", 57, 0),
        ("vfork", 58, 0),
        ("clone for a process", 56, 0x0120_0011),
    ];
    for (name, call, flags) in making {
        assert_eq!(judge(&ordinary, AMD64, call, [flags, 0]), ALLOWED, "{name}");
        assert_eq!(judge(&strict, AMD64, call, [flags, 0]), REFUSED, "{name}");
    }
}
