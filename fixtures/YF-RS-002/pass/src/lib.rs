pub fn f(x: i32) -> Result<i32, &'static str> { if x < 0 { Err("bad") } else { Ok(x) } }
