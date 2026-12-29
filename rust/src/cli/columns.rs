//! Prints rows in columns that line up under headings.

use std::io::{self, BufWriter, Write};

use super::output::{Output, readable};

/// What stands in a row, one cell for each heading. A cell can hold any bytes, which are made safe to print.
pub type Row<const COUNT: usize> = [Vec<u8>; COUNT];

/// Prints rows as they come. The headings are printed before the first row, and never without one.
pub struct Columns<const COUNT: usize> {
    output: BufWriter<Output>,
    headings: [&'static str; COUNT],
    /// How many characters each column takes.
    widths: [usize; COUNT],
    pub has_rows: bool,
}

impl<const COUNT: usize> Columns<COUNT> {
    /// Returns columns that are wide enough for their headings.
    pub fn new(headings: [&'static str; COUNT]) -> io::Result<Self> {
        Ok(Self {
            output: BufWriter::new(Output::open()?),
            headings,
            widths: headings.map(str::len),
            has_rows: false,
        })
    }

    /// Makes the columns wide enough for the row. Rows that are printed after it line up.
    pub fn fit(&mut self, row: &Row<COUNT>) {
        for (width, cell) in self.widths.iter_mut().zip(row) {
            *width = readable(cell).chars().count().max(*width);
        }
    }

    /// Prints the row.
    pub fn print(&mut self, row: &Row<COUNT>) -> io::Result<()> {
        if !self.has_rows {
            self.has_rows = true;
            self.print_line(&self.headings.map(str::to_owned))?;
        }
        self.print_line(&row.each_ref().map(|cell| readable(cell)))
    }

    /// Writes what is not written yet.
    pub fn finish(mut self) -> io::Result<()> {
        self.output.flush()
    }

    /// Prints the texts as one line, with nothing after the last.
    fn print_line(&mut self, texts: &[String; COUNT]) -> io::Result<()> {
        let mut line = String::new();
        for (text, width) in texts.iter().zip(self.widths) {
            line.push_str(&format!("{text:width$}  "));
        }
        let last = texts.last().map_or("", String::as_str);
        let padded = self.widths.last().map_or(0, |&width| {
            width.saturating_sub(last.chars().count()) + "  ".len()
        });
        line.truncate(line.len() - padded);
        line.push('\n');
        self.output.write_all(line.as_bytes())
    }
}

/// Prints the rows under the headings, and nothing when there are no rows.
pub fn print_rows<const COUNT: usize>(
    headings: [&'static str; COUNT],
    rows: &[Row<COUNT>],
) -> io::Result<()> {
    let mut columns = Columns::new(headings)?;
    for row in rows {
        columns.fit(row);
    }
    for row in rows {
        columns.print(row)?;
    }
    columns.finish()
}
