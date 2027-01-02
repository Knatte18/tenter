//! The score by which the kernel chooses what it ends when memory runs out. The highest goes first.

use std::fs::File;
use std::io;
use std::os::unix::fs::FileExt;

/// The highest number that the kernel takes.
const HIGHEST: i32 = 1000;

/// What this process adds to its own score, held open.
pub struct OwnScore(File);

impl OwnScore {
    /// Opens it. The kernel allows that only while other programs of the user may read the memory of this process.
    pub fn open() -> io::Result<Self> {
        let mut options = File::options();
        let file = options.read(true).write(true);
        file.open("/proc/self/oom_score_adj").map(Self)
    }

    /// Does the work while the score is higher by `more` thousandths of the memory there is, and sets it back.
    /// What the work starts keeps the higher score.
    pub fn raise_while<T>(&self, more: u16, work: impl FnOnce() -> io::Result<T>) -> io::Result<T> {
        let mut told = [0; 8];
        let count = self.0.read_at(&mut told, 0)?;
        let own = str::from_utf8(&told[..count])
            .ok()
            .and_then(|own| own.trim_end().parse::<i32>().ok())
            .ok_or(io::ErrorKind::InvalidData)?;
        self.set((own + i32::from(more)).min(HIGHEST))?;
        let done = work();
        self.set(own)?;
        done
    }

    /// Sets the number.
    fn set(&self, number: i32) -> io::Result<()> {
        self.0.write_all_at(number.to_string().as_bytes(), 0)
    }
}
