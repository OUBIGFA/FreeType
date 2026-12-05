"""Extract the fixed 7paws palette/layout data for the native Go renderer.

Only literal data and the two keyboard offsets are accepted. No JavaScript is
executed. The renderer and animation are maintained as Go source.
"""
import ast
import hashlib
import json
from pathlib import Path
import re
import sys

UPSTREAM_SHA256 = "4cbc0e5c5edb862ea11133df57c4ffee1896c26ef5a317fa8e13f29a21fb4d04"

def literal(source):
    source = re.sub(r'([{,]\s*)(\w+)\s*:', r"\1'\2':", source)
    return ast.literal_eval(source)


def extract(source):
    def array(name):
        return re.search(r'const ' + name + r' = (\[.*?\n\]);', source, re.S).group(1)

    rows = literal(array('ROWS'))
    keys65 = []
    for y, row in enumerate(rows):
        x = 0
        for code, width, label in row:
            keys65.append(dict(code=code, label=label, x=x, y=y, width=width, height=1, accent=''))
            x += width
    layouts = {'65': dict(units=15, rows=5, keys=keys65)}
    for name, units in [('98', 19.6), ('104', 22.7)]:
        keys = []
        for match in re.finditer(r'K\((.*?)\)', array('KEYS_' + name), re.S):
            arguments = match.group(1).replace('NAV_X', '15.35').replace('NUM_X', '18.7')
            arguments = re.sub(r'\b(\d+(?:\.\d+)?)\s*\+\s*(\d+(?:\.\d+)?)', lambda m: str(float(m[1]) + float(m[2])), arguments)
            values = literal('[' + arguments + ']')
            code, label, x, y = values[:4]
            extra = values[5] if len(values) > 5 else {}
            keys.append(dict(code=code, label=label, x=x, y=y, width=values[4] if len(values) > 4 else 1, height=extra.get('rowSpan', 1), accent=extra.get('accent', '')))
        layouts[name] = dict(units=units, rows=6.25, keys=keys)
    return dict(coats=literal(array('COATS')), layouts=layouts)


def main():
    source_path = Path(sys.argv[1])
    raw = source_path.read_bytes()
    if hashlib.sha256(raw).hexdigest() != UPSTREAM_SHA256:
        raise SystemExit('7paws source changed; review the model and data before importing')
    source = raw.decode('utf-8')
    result = extract(source)
    if len(result['coats']) != 13 or len(result['layouts']['104']['keys']) != 104 or len(result['layouts']['98']['keys']) != 98:
        raise SystemExit('Unexpected upstream data; review the fixed source before importing')
    result['source'] = dict(project='7paws', revision='459fdb11000a060b0adc430065737555f91ba139', sha256=hashlib.sha256(raw).hexdigest(), license='MIT')
    target = Path(__file__).resolve().parents[1] / 'windows/app/mascot/native_presets.json'
    target.write_text(json.dumps(result, ensure_ascii=False, indent=2) + '\n', encoding='utf-8', newline='\n')


if __name__ == '__main__':
    main()
