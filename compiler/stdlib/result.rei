// The `result` module of the rei standard library, written in rei and
// auto-imported as part of the prelude. Result models success (`Ok`) or failure
// (`Err`); the constructors are available unqualified everywhere.
pub type Result<a, e> = Ok(a) | Err(e)

// map applies f to the Ok value, leaving an Err untouched.
pub fn map(r: Result<a, e>, f: fn(a) -> b) -> Result<b, e> {
    match r {
        .Ok(x)  -> Ok(f(x)),
        .Err(z) -> Err(z)
    }
}

// try chains a Result-returning step (monadic bind); the `use` form specializes
// to an early `Err` return.
pub fn try(r: Result<a, e>, f: fn(a) -> Result<b, e>) -> Result<b, e> {
    match r {
        .Ok(x)  -> f(x),
        .Err(z) -> Err(z)
    }
}

// map_err applies f to the Err value, leaving an Ok untouched.
pub fn map_err(r: Result<a, e>, f: fn(e) -> g) -> Result<a, g> {
    match r {
        .Ok(x)  -> Ok(x),
        .Err(z) -> Err(f(z))
    }
}
