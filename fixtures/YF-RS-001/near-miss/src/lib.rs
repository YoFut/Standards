#[derive(Clone)]
pub struct CustomValue;

impl CustomValue {
    pub fn unwrap(self) -> i32 {
        0
    }

    pub fn expect(self, _message: &str) -> i32 {
        0
    }
}

pub fn custom_calls(value: CustomValue) -> i32 {
    value.clone().expect("custom") + value.unwrap()
}