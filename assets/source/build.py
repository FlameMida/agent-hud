"""Rebuild the design package. Screenshots are deliberately left untouched."""

import argparse
import json
from pathlib import Path

from brand import export_brand
from diagrams import export_readme
from graphics import SOURCE
from modules import export_modules

if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--output", type=Path, default=SOURCE.parent)
    output = parser.parse_args().output
    locales = json.loads((SOURCE / "labels.json").read_text())
    export_modules(output / "brand" / "modules")
    export_brand(output / "brand", locales)
    export_readme(output / "readme", locales)
