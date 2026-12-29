//! The system call filters, and which of them each kind of tent runs under.
//!
//! A filter is a program of the kernel's own steps, for the amd64 processor.

use rustix::io::Errno;
use seccompiler::sock_filter;
use serde::{Deserialize, Serialize};

// The codes of the steps, from linux/bpf_common.h.

/// `BPF_LD | BPF_W | BPF_ABS`
const LOAD: u16 = 0x20;
/// `BPF_JMP | BPF_JEQ | BPF_K`
const JUMP_IF_EQUAL: u16 = 0x15;
/// `BPF_JMP | BPF_JGE | BPF_K`
const JUMP_IF_AT_LEAST: u16 = 0x35;
/// `BPF_JMP | BPF_JSET | BPF_K`
const JUMP_IF_ANY_BIT_IN: u16 = 0x45;
/// `BPF_RET | BPF_K`
const GIVE_ANSWER: u16 = 0x06;

// The answers that a filter gives, from linux/seccomp.h.

const ALLOW: u32 = 0x7fff_0000;
const KILL_PROCESS: u32 = 0x8000_0000;
/// The lower half of an answer that refuses a call has the number of the error.
const REFUSE: u32 = 0x0005_0000 | Errno::PERM.raw_os_error().cast_unsigned();
/// The call seems to be missing in the kernel.
const SEEM_MISSING: u32 = 0x0005_0000 | Errno::NOSYS.raw_os_error().cast_unsigned();

// Where a filter finds what it judges, from struct seccomp_data.

const CALL_OFFSET: u32 = 0;
const PROCESSOR_OFFSET: u32 = 4;
const ARGUMENTS_OFFSET: u32 = 16;

/// `AUDIT_ARCH_X86_64`
const PROCESSOR: u32 = 0xc000_003e;
/// The lowest number of a call in the x32 set.
const X32_CALLS: u32 = 0x4000_0000;
/// Every flag of clone that makes a namespace.
const NEW_NAMESPACES: u32 = 0x7e02_0000;
/// A flag of unshare only.
const NEW_TIME_NAMESPACE: u32 = 0x80;
/// The flag of clone that makes a thread of the calling process, and no process.
const NEW_THREAD: u32 = 0x1_0000;

// The numbers of the calls whose arguments decide, and of those that make a process.

const CALL_IOCTL: u32 = 16;
const CALL_SOCKET: u32 = 41;
const CALL_CLONE: u32 = 56;
const CALL_FORK: u32 = 57;
const CALL_VFORK: u32 = 58;
const CALL_PERSONALITY: u32 = 135;
const CALL_UNSHARE: u32 = 272;
const CALL_CLONE3: u32 = 435;

// The two uses of ioctl that type into a terminal.

/// `TIOCSTI`
const TYPE_INTO_TERMINAL: u32 = 0x5412;
/// `TIOCLINUX`
const CONTROL_CONSOLE: u32 = 0x541c;

// The kinds of socket that are let through.

const AF_UNIX: u32 = 1;
const AF_INET: u32 = 2;
const AF_INET6: u32 = 10;
const AF_NETLINK: u32 = 16;

/// The numbers of the calls that are always refused.
const REFUSED_CALLS: [u32; 39] = [
    165, // mount
    166, // umount2
    155, // pivot_root
    428, // open_tree
    429, // move_mount
    430, // fsopen
    431, // fsconfig
    432, // fsmount
    433, // fspick
    442, // mount_setattr
    308, // setns
    321, // bpf
    298, // perf_event_open
    323, // userfaultfd
    425, // io_uring_setup
    426, // io_uring_enter
    427, // io_uring_register
    250, // keyctl
    248, // add_key
    249, // request_key
    175, // init_module
    313, // finit_module
    176, // delete_module
    246, // kexec_load
    320, // kexec_file_load
    169, // reboot
    167, // swapon
    168, // swapoff
    163, // acct
    179, // quotactl
    443, // quotactl_fd
    304, // open_by_handle_at
    103, // syslog
    172, // iopl
    173, // ioperm
    164, // settimeofday
    227, // clock_settime
    212, // lookup_dcookie
    153, // vhangup
];

/// The kinds of tent, each of which decides the filter that the tent runs under.
#[derive(Clone, Copy, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "kebab-case")]
pub enum Made {
    /// The tent of a user's program, or one that is only made, checked and ended.
    Tent,
    /// A git room whose program takes the place of the first one.
    RoomForTheCommand,
    /// A git room that is closed for writing and takes orders.
    RoomForQuestions,
}

impl Made {
    /// Returns the filter that the whole tent runs under.
    /// The program of each order in the room for questions must get the one without processes too.
    pub fn filter(self) -> Vec<sock_filter> {
        match self {
            Self::Tent | Self::RoomForQuestions => ordinary(),
            Self::RoomForTheCommand => without_processes(),
        }
    }
}

/// Returns the filter that refuses what could harm the tent and ordinary programs do not need.
fn ordinary() -> Vec<sock_filter> {
    assemble(&REFUSED_CALLS, refuse_flags(CALL_CLONE, NEW_NAMESPACES))
}

/// Returns the filter that also refuses to make a process.
/// A process can still make threads, and become another program.
pub fn without_processes() -> Vec<sock_filter> {
    let refused = [REFUSED_CALLS.as_slice(), &[CALL_FORK, CALL_VFORK]].concat();
    let judge_clone = [
        step(JUMP_IF_EQUAL, 0, 5, CALL_CLONE),
        load_argument(0),
        step(JUMP_IF_ANY_BIT_IN, 1, 0, NEW_NAMESPACES),
        step(JUMP_IF_ANY_BIT_IN, 1, 0, NEW_THREAD),
        answer(REFUSE),
        answer(ALLOW),
    ];
    assemble(&refused, judge_clone)
}

/// Returns the filter as the bytes that the kernel reads it from.
pub fn to_bytes(filter: &[sock_filter]) -> Vec<u8> {
    let bytes = filter.iter().flat_map(|step| {
        let [code_0, code_1] = step.code.to_ne_bytes();
        let [k_0, k_1, k_2, k_3] = step.k.to_ne_bytes();
        [code_0, code_1, step.jt, step.jf, k_0, k_1, k_2, k_3]
    });
    bytes.collect()
}

/// Returns a filter that refuses the calls in `always`, and judges clone by the steps in `judge_clone`.
/// Those must leave every other call to what comes after them.
fn assemble(
    always: &[u32],
    judge_clone: impl IntoIterator<Item = sock_filter>,
) -> Vec<sock_filter> {
    let mut filter = vec![
        step(LOAD, 0, 0, PROCESSOR_OFFSET),
        step(JUMP_IF_EQUAL, 1, 0, PROCESSOR),
        answer(KILL_PROCESS),
        step(LOAD, 0, 0, CALL_OFFSET),
        step(JUMP_IF_AT_LEAST, 0, 1, X32_CALLS),
        answer(REFUSE),
    ];
    for &call in always {
        filter.extend([step(JUMP_IF_EQUAL, 0, 1, call), answer(REFUSE)]);
    }
    // A filter cannot see the flags of clone3, and the C library uses clone when clone3 is missing.
    filter.extend([step(JUMP_IF_EQUAL, 0, 1, CALL_CLONE3), answer(SEEM_MISSING)]);
    filter.extend(judge_clone);
    filter.extend(refuse_flags(
        CALL_UNSHARE,
        NEW_NAMESPACES | NEW_TIME_NAMESPACE,
    ));
    filter.extend([
        step(JUMP_IF_EQUAL, 0, 5, CALL_IOCTL),
        load_argument(1),
        step(JUMP_IF_EQUAL, 1, 0, TYPE_INTO_TERMINAL),
        step(JUMP_IF_EQUAL, 0, 1, CONTROL_CONSOLE),
        answer(REFUSE),
        answer(ALLOW),
    ]);
    filter.extend([
        step(JUMP_IF_EQUAL, 0, 7, CALL_SOCKET),
        load_argument(0),
        step(JUMP_IF_EQUAL, 4, 0, AF_UNIX),
        step(JUMP_IF_EQUAL, 3, 0, AF_INET),
        step(JUMP_IF_EQUAL, 2, 0, AF_INET6),
        step(JUMP_IF_EQUAL, 1, 0, AF_NETLINK),
        answer(REFUSE),
        answer(ALLOW),
    ]);
    // The values 0 and 0xffffffff set nothing that makes the tent weaker: the ordinary kind, and a question.
    filter.extend([
        step(JUMP_IF_EQUAL, 0, 5, CALL_PERSONALITY),
        load_argument(0),
        step(JUMP_IF_EQUAL, 2, 0, 0),
        step(JUMP_IF_EQUAL, 1, 0, u32::MAX),
        answer(REFUSE),
        answer(ALLOW),
        answer(ALLOW),
    ]);
    filter
}

/// Returns the steps that refuse a call when its first argument has any of the flags.
fn refuse_flags(call: u32, flags: u32) -> [sock_filter; 5] {
    [
        step(JUMP_IF_EQUAL, 0, 4, call),
        load_argument(0),
        step(JUMP_IF_ANY_BIT_IN, 0, 1, flags),
        answer(REFUSE),
        answer(ALLOW),
    ]
}

/// Returns the step that loads the lower half of an argument of the call, counted from zero.
fn load_argument(number: u32) -> sock_filter {
    step(LOAD, 0, 0, ARGUMENTS_OFFSET + number * 8)
}

/// Returns the step that ends the filter with the answer.
fn answer(value: u32) -> sock_filter {
    step(GIVE_ANSWER, 0, 0, value)
}

/// Returns one step of a filter. A jump skips `if_true` or `if_false` steps.
fn step(code: u16, if_true: u8, if_false: u8, value: u32) -> sock_filter {
    sock_filter {
        code,
        jt: if_true,
        jf: if_false,
        k: value,
    }
}
