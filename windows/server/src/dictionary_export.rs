//! 迁移词表只包含显式选择的来源；不改学习层，不把后台导出变成输入路径工作。
use crate::store::{dictionary_name, write_atomic, Store};
use freetype_protocol::ImportReport;
use std::{collections::BTreeMap, fs, path::Path};
use wowtype_core::msime;

pub(crate) fn export(
    store: &Store,
    path: &Path,
    names: &[String],
    learning: bool,
    words: Vec<(String, String, f64)>,
    main: Option<&str>,
) -> Result<ImportReport, String> {
    if names.is_empty() && !learning && main.is_none() {
        return Err("请至少选择一项词库来源".into());
    }
    let mut entries = BTreeMap::<(String, String), u32>::new();
    let mut merged = 0;
    let mut add = |word: String, code: String, weight: u32| -> Result<(), String> {
        if word.is_empty()
            || code.is_empty()
            || word.contains(['\t', '\r', '\n', '\0'])
            || code.contains(['\t', '\r', '\n', '\0'])
        {
            return Err("词条包含空内容或无法导出的分隔符".into());
        }
        // 中文词统一完整读音；英文及混输编码保留原样，交给目标格式明确处理。
        let code = if word.chars().any(|c| c.is_ascii_alphabetic()) {
            code
        } else {
            msime::normalize_pinyin(&code).ok_or("词条的完整拼音无效")?
        };
        if let Some(previous) = entries.get_mut(&(word.clone(), code.clone())) {
            *previous = (*previous).max(weight);
            merged += 1;
        } else {
            entries.insert((word, code), weight);
        }
        Ok(())
    };
    for name in names {
        if dictionary_name(name).as_deref() != Some(name) {
            return Err("词库名称无效".into());
        }
        let text = fs::read_to_string(store.dir().join("dicts").join(format!("{name}.txt")))
            .map_err(|e| format!("读取词库「{name}」失败：{e}"))?;
        let parsed = msime::parse_dictionary(&text);
        if !parsed.errors.is_empty() {
            return Err(format!("词库「{name}」包含无效词条；请先修正再导出"));
        }
        for item in parsed.items {
            add(item.word, item.pinyin, item.weight)?;
        }
    }
    if let Some(main) = main {
        if main.is_empty() {
            return Err("尚未选择自定义主词库".into());
        }
        let text = fs::read_to_string(main).map_err(|e| format!("读取自定义主词库失败：{e}"))?;
        wowtype_core::MemoryLexicon::validate_tsv_str(&text)
            .map_err(|e| format!("主词库无效：{e}"))?;
        for line in text
            .lines()
            .map(str::trim_end)
            .filter(|line| !line.trim().is_empty() && !line.starts_with('#'))
        {
            let cols: Vec<_> = line.split('\t').collect();
            if cols.len() != 3 {
                return Err("主词库应为拼音、词语、词频三列".into());
            }
            let weight: f64 = cols[2].parse().map_err(|_| "主词库词频无效")?;
            if !weight.is_finite() || weight < 0.0 {
                return Err("主词库词频必须是有限的非负数".into());
            }
            add(
                cols[1].into(),
                cols[0].into(),
                weight.clamp(1.0, u32::MAX as f64) as u32,
            )?;
        }
    }
    for (code, word, weight) in words {
        add(word, code, weight.clamp(1.0, u32::MAX as f64) as u32)?;
    }
    if entries.is_empty() {
        return Err("所选来源没有可导出的词条".into());
    }
    let mut text = String::new();
    for ((word, code), weight) in &entries {
        text.push_str(&format!("{word}\t{code}\t{weight}\n"));
    }
    write_atomic(path, &text).map_err(|e| format!("写入迁移词表失败：{e}"))?;
    Ok(ImportReport {
        added: entries.len(),
        skipped: merged,
        note: Some(format!(
            "已汇总 {} 条；合并 {merged} 条重复词条",
            entries.len()
        )),
        ..Default::default()
    })
}
