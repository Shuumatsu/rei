import "strconv"
import "net/http" as http

pub type Color = Red | Green | Blue derive(Eq, Ord, Show)

type Point = { x: Int, y: Int }

type Tree<a> where a: Ord = Leaf | Node { left: Tree<a>, value: a, right: Tree<a> }

interface Show {
    fn show(&self) -> String
}

interface Named: Show {
    fn name(&self) -> String
}

impl Point {
    fn show(&self) -> String {
        self.label
    }
}

pub fn classify(n: Int) -> Color {
    if n < 0 {
        .Red
    } else {
        .Green
    }
}
