//! Compile the unmodified Rime stroke dictionary into a sorted, allocation-free
//! lookup. Parsing happens at build time, never on the first filtering key.
use std::{collections::BTreeMap, env, fs, path::PathBuf};

fn main() {
    println!("cargo:rerun-if-changed=data/stroke.dict.yaml");
    let source = fs::read_to_string("data/stroke.dict.yaml").expect("Rime stroke dictionary");
    let mut entries: BTreeMap<char, Vec<&str>> = BTreeMap::new();
    for line in source.lines() {
        let Some((text, code)) = line.split_once('\t') else {
            continue;
        };
        let mut chars = text.chars();
        let Some(ch) = chars.next() else { continue };
        if chars.next().is_some() {
            continue;
        }
        let code = code.split_whitespace().next().expect("stroke code");
        assert!(!code.is_empty() && code.bytes().all(|b| b"hspnz".contains(&b)));
        let codes = entries.entry(ch).or_default();
        if !codes.contains(&code) {
            codes.push(code);
        }
    }
    let (mut index, mut codes) = (Vec::new(), Vec::new());
    for (ch, variants) in entries {
        index.extend_from_slice(&(ch as u32).to_le_bytes());
        index.extend_from_slice(&(codes.len() as u32).to_le_bytes());
        codes.extend_from_slice(variants.join(" ").as_bytes());
        codes.push(b'\n');
    }
    let out = PathBuf::from(env::var_os("OUT_DIR").unwrap());
    fs::write(out.join("stroke-index.bin"), index).unwrap();
    fs::write(out.join("stroke-codes.bin"), codes).unwrap();
}
