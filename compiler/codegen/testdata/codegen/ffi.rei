import "strconv"
import "strings"

fn parse_and_double(s: String) -> Result<Int, Error> {
    use n <- result::try(result::from_go(strconv::atoi(s)));
    Ok(n * 2)
}

fn main() -> Unit {
    let shout = strings::toUpper("hello");
    let r = match parse_and_double("21") {
        Ok(v) -> v,
        Err(_) -> -1
    };
    let bad = match parse_and_double("xyz") {
        Ok(v) -> v,
        Err(_) -> -1
    };
    print_string(shout);
    print_int(r + bad)
}
