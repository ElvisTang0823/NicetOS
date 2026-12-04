import ast
import json
from pathlib import Path


ROOT = Path(__file__).resolve().parents[1]


def validate_python_sources():
    paths = [ROOT / "main.py", *sorted((ROOT / "python").glob("*.py"))]
    for path in paths:
        ast.parse(path.read_text(encoding="utf-8"), filename=str(path))
    print(f"Validated {len(paths)} Python files")


def validate_domain_lists():
    paths = [ROOT / "data" / "blacklist.json", ROOT / "data" / "whitelist.json"]
    for path in paths:
        data = json.loads(path.read_text(encoding="utf-8"))
        if not isinstance(data, dict):
            raise ValueError(f"{path} must contain a JSON object")
        for key, value in data.items():
            if isinstance(value, str):
                continue
            if isinstance(value, list) and all(isinstance(item, str) for item in value):
                continue
            raise ValueError(f"{path} has an invalid value for hash {key}")
    print("Validated blacklist and whitelist JSON")


if __name__ == "__main__":
    validate_python_sources()
    validate_domain_lists()
