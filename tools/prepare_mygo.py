"""Materialize the locked mygo source with the FreeType tray metrics patch."""
import hashlib
import json
import os
from pathlib import Path
import subprocess
import tempfile
import zipfile


ROOT = Path(__file__).resolve().parents[1]
APP = ROOT / "windows/app"
MODULE = "github.com/egoist/mygo"
PATCH = ROOT / "third_party/patches/mygo-tray-menu.patch"


def prepare():
    with (ROOT / "third_party/manifests/upstreams.json").open(encoding="utf-8") as stream:
        source = next(item for item in json.load(stream)["sources"] if item["name"] == "mygo")
    version = source["version"]
    digest = hashlib.sha256(PATCH.read_bytes()).hexdigest()[:12]
    destination = ROOT / ".local" / f"mygo-{version}-tray-{digest}"
    # A changed patch gets a new immutable directory. Parallel preparations
    # publish only a completely extracted, successfully patched module.
    relative = os.path.relpath(destination, APP).replace(os.sep, "/")
    if f"replace {MODULE} {version} => {relative}" not in (APP / "go.mod").read_text(encoding="utf-8").splitlines():
        raise ValueError("go.mod must use the registered mygo tray patch: " + relative)
    if destination.is_dir():
        return destination
    download = json.loads(subprocess.check_output(
        ["go", "mod", "download", "-json", MODULE + "@" + version], cwd=APP, encoding="utf-8"))
    checksum = f"{MODULE} {version} {download['Sum']}"
    if checksum not in (APP / "go.sum").read_text(encoding="utf-8").splitlines():
        raise ValueError("mygo source does not match go.sum")
    scratch = ROOT / "_temp"
    scratch.mkdir(exist_ok=True)
    destination.parent.mkdir(exist_ok=True)
    with tempfile.TemporaryDirectory(prefix="mygo-tray-", dir=scratch) as work:
        with zipfile.ZipFile(download["Zip"]) as archive:
            archive.extractall(work)
        module = Path(work) / (MODULE + "@" + version)
        # Apply paths relative to the upstream module even inside our checkout.
        env = {**os.environ, "GIT_CEILING_DIRECTORIES": str(module.parent)}
        subprocess.run(["git", "apply", "--no-index", str(PATCH)], cwd=module, env=env, check=True)
        try:
            module.rename(destination)
        except FileExistsError:
            if not destination.is_dir():
                raise
    return destination


if __name__ == "__main__":
    print(prepare())
