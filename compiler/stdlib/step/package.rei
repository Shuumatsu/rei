pub type Step<s, r> = Continue(s) | Done(r)

pub fn iterate(state: s, f: fn(s) -> Step<s, r>) -> r {
    match f(state) {
        .Continue(next) -> iterate(next, f),
        .Done(result)   -> result
    }
}

pub fn try(r: Result<a, e>, f: fn(a) -> Step<s, Result<b, e>>) -> Step<s, Result<b, e>> {
    match r {
        .Ok(x)  -> f(x),
        .Err(z) -> Step::Done(Err(z))
    }
}

pub fn then(o: Option<a>, f: fn(a) -> Step<s, Option<b>>) -> Step<s, Option<b>> {
    match o {
        .Some(x) -> f(x),
        .None    -> Step::Done(None)
    }
}
