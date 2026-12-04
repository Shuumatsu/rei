import "os"

fn main() -> Unit {
    match os::getenv("REI_TAILMAIN") {
        "" -> print_int(0),
        mode if mode == "again" -> main(),
        _ -> main()
    }
}
