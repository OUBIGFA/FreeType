//! Five-stroke prefixes, using the complete Rime dictionary and all its variants.
//! Data provenance and licensing: the rime-stroke entry in
//! third_party/manifests/upstreams.json.
const INDEX: &[u8] = include_bytes!(concat!(env!("OUT_DIR"), "/stroke-index.bin"));
const CODES: &[u8] = include_bytes!(concat!(env!("OUT_DIR"), "/stroke-codes.bin"));

pub(crate) fn matches(text: &str, prefix: &str) -> bool {
    let Some(ch) = text.chars().next() else {
        return false;
    };
    let record = |i: usize| {
        let row = &INDEX[i * 8..i * 8 + 8];
        (
            u32::from_le_bytes(row[..4].try_into().unwrap()),
            u32::from_le_bytes(row[4..].try_into().unwrap()) as usize,
        )
    };
    let (mut lo, mut hi) = (0, INDEX.len() / 8);
    while lo < hi {
        let mid = lo + (hi - lo) / 2;
        match record(mid).0.cmp(&(ch as u32)) {
            std::cmp::Ordering::Less => lo = mid + 1,
            std::cmp::Ordering::Greater => hi = mid,
            std::cmp::Ordering::Equal => {
                let start = record(mid).1;
                let end = if mid + 1 == INDEX.len() / 8 {
                    CODES.len()
                } else {
                    record(mid + 1).1
                };
                return CODES[start..end - 1]
                    .split(|b| *b == b' ')
                    .any(|code| code.starts_with(prefix.as_bytes()));
            }
        }
    }
    false
}
