"""Stage the pinned, unmodified converter CLI and its private .NET runtime."""
import argparse
import hashlib
import json
import os
from pathlib import Path
import shutil
import subprocess
import urllib.request
import zipfile

ROOT = Path(__file__).resolve().parents[1]
MANIFEST = ROOT / "third_party/manifests/dictionary-converter.json"
CACHE = ROOT / ".local/dependencies/imewlconverter-7ffec25f"
PAYLOAD = ROOT / ".local/build/dictionary-converter"
NOTICES = ROOT / ".local/build/dictionary-converter-notices"
SOURCES = ROOT / ".local/third-party/dictionary-converter-sources.zip"


def checked_input(record, path):
    algorithm = "sha512" if "sha512" in record else "sha256"
    if not path.exists():
        path.parent.mkdir(parents=True, exist_ok=True)
        aria = os.environ.get("FREETYPE_ARIA2") or shutil.which("aria2-next")
        if aria:
            subprocess.run([aria, "--auto-file-renaming=false", "--allow-overwrite=true",
                            "-d", str(path.parent), "-o", path.name, record["url"]], check=True)
        else:
            with urllib.request.urlopen(record["url"], timeout=120) as source, path.open("wb") as target:
                shutil.copyfileobj(source, target)
    if hashlib.new(algorithm, path.read_bytes()).hexdigest() != record[algorithm]:
        raise ValueError(f"Dictionary converter input checksum mismatch: {path.name}")
    return path


def normalized_catalog(raw):
    data = json.loads(raw)
    if data.get("schema") != 1 or not data.get("ok"):
        raise ValueError("Unsupported converter format catalog")
    for kind in ("importFormats", "exportFormats"):
        for row in data[kind]:
            if row["id"] == "self":
                row.update(name="通用词表（词语、编码、词频）", extension=".tsv")
            if row["id"] == "rime" and kind == "exportFormats":
                row.update(name="Rime 词库（小狼毫／鼠须管）", extension=".dict.yaml")
    return data


def prepare(write_catalog=False):
    manifest = json.loads(MANIFEST.read_text(encoding="utf-8"))
    records = [manifest[k] for k in ("release", "source", "runtime")]
    records += [dict(row, file="sources/" + row["name"] + ".zip") for row in manifest["dependencySources"]]
    records += manifest["packages"]
    archives = [checked_input(row, CACHE / row["file"]) for row in records]
    PAYLOAD.mkdir(parents=True, exist_ok=True)
    NOTICES.mkdir(parents=True, exist_ok=True)
    executable = PAYLOAD / "ImeWlConverterCmd.exe"
    with zipfile.ZipFile(CACHE / manifest["release"]["file"]) as archive:
        data = archive.read("cli/ImeWlConverterCmd.exe")
        if hashlib.sha256(data).hexdigest() != manifest["executableSha256"]:
            raise ValueError("Converter executable does not match the pinned release")
        if not executable.exists() or executable.read_bytes() != data:
            executable.write_bytes(data)
    # Check every staged runtime byte against the publisher-pinned archive; no installed runtime dependency.
    with zipfile.ZipFile(CACHE / manifest["runtime"]["file"]) as archive:
        for name in archive.namelist():
            if name.endswith("/"):
                continue
            target = PAYLOAD / "runtime" / name
            data = archive.read(name)
            if not target.exists() or target.read_bytes() != data:
                target.parent.mkdir(parents=True, exist_ok=True)
                target.write_bytes(data)
            if Path(name).name in ("LICENSE.txt", "ThirdPartyNotices.txt"):
                (NOTICES / ("dotnet-" + Path(name).name)).write_bytes(data)
    with zipfile.ZipFile(CACHE / manifest["source"]["file"]) as archive:
        license_path = "imewlconverter-" + manifest["revision"] + "/LICENSE"
        (NOTICES / "LICENSE-imewlconverter.txt").write_bytes(archive.read(license_path))
    for source in manifest["dependencySources"]:
        with zipfile.ZipFile(CACHE / "sources" / (source["name"] + ".zip")) as archive:
            for name in source["licenses"]:
                (NOTICES / (source["name"] + "-" + Path(name).name + ".txt")).write_bytes(archive.read(name))
    for package in manifest["packages"]:
        with zipfile.ZipFile(CACHE / package["file"]) as archive:
            for name in archive.namelist():
                if "notice" in Path(name).name.lower() and not name.endswith("/"):
                    (NOTICES / (package["name"] + "-" + Path(name).name)).write_bytes(archive.read(name))
    SOURCES.parent.mkdir(parents=True, exist_ok=True)
    # Include the original GPL source, MPL/other dependency source and exact dependency packages.
    # Runtime licenses are retained; the unmodified MIT runtime has a fixed public source URL.
    with zipfile.ZipFile(SOURCES, "w", zipfile.ZIP_STORED) as bundle:
        def add(name, data):
            bundle.writestr(zipfile.ZipInfo(name, date_time=(1980, 1, 1, 0, 0, 0)), data)
        for path in archives:
            if path.name in (manifest["release"]["file"], manifest["runtime"]["file"]):
                continue
            add(path.relative_to(CACHE).as_posix(), path.read_bytes())
        add("dictionary-converter.json", MANIFEST.read_bytes())
        add("prepare_dictionary_converter.py", Path(__file__).read_bytes())
        add("BUILD.txt", "Unmodified IME WL Converter 3.7.0 CLI. Source revision and package digests are in dictionary-converter.json.\n"
                        "Extract source.zip. With .NET SDK 10, set PACKAGE_VERSION=3.7.0 and run:\n"
                        "dotnet publish src/ImeWlConverterCmd -c Release -r win-x64 --self-contained false\n"
                        "FreeType ships the publisher's original CLI and a separate, unmodified .NET runtime.\n")
    environment = dict(os.environ, DOTNET_ROOT=str(PAYLOAD / "runtime"), DOTNET_ROOT_X64=str(PAYLOAD / "runtime"),
                       DOTNET_MULTILEVEL_LOOKUP="0", DOTNET_ROLL_FORWARD="LatestPatch")
    raw = subprocess.check_output([str(executable), "--list-formats", "--json"], env=environment)
    catalog = normalized_catalog(raw)
    catalog_path = ROOT / "windows/app/dictionary_formats.json"
    if write_catalog:
        catalog_path.write_text(json.dumps(catalog, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")
    elif json.loads(catalog_path.read_text(encoding="utf-8")) != catalog:
        raise ValueError("Packaged converter capabilities differ from the UI catalog")
    hashes = {p.relative_to(PAYLOAD).as_posix(): hashlib.sha256(p.read_bytes()).hexdigest()
              for p in sorted(PAYLOAD.rglob("*")) if p.is_file() and p.name != "manifest.json"}
    (PAYLOAD / "manifest.json").write_text(json.dumps({"version": manifest["version"], "runtime": manifest["runtime"]["version"],
        "files": hashes}, indent=2) + "\n", encoding="utf-8")
    print(f"Dictionary converter ready: {len(catalog['importFormats'])} input formats, {len(catalog['exportFormats'])} output formats")
    return manifest


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--write-catalog", action="store_true")
    prepare(parser.parse_args().write_catalog)
