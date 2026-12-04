"""Build the résumé PDF fallback from Go Regular, Droid Sans Fallback Full and Roboto Regular.

Run with Python and fontTools 4.68.0. See SOURCES.md for the upstream versions.
"""
import argparse
import gzip
import unicodedata
from pathlib import Path
from tempfile import TemporaryDirectory

from fontTools import subset
from fontTools.merge import Merger
from fontTools.ttLib import TTFont
from fontTools.ttLib.scaleUpem import scale_upem


def prepare_font(font, characters, units, destination):
    options = subset.Options()
    options.hinting = False
    options.layout_features = []
    for table in ("GSUB", "GPOS", "GDEF", "vhea", "vmtx", "kern", "DSIG", "MVAR", "VDMX"):
        if table in font:
            del font[table]
    selected = subset.Subsetter(options=options)
    selected.populate(unicodes=characters)
    selected.subset(font)
    if font["head"].unitsPerEm != units:
        scale_upem(font, units)
    font.save(destination)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("go_regular", type=Path)
    parser.add_argument("droid_fallback", type=Path)
    parser.add_argument("roboto_regular", type=Path)
    parser.add_argument("output", type=Path)
    args = parser.parse_args()
    regular = TTFont(args.go_regular)
    droid = TTFont(args.droid_fallback)
    roboto = TTFont(args.roboto_regular)
    base = set(regular.getBestCmap())
    ranges = [(0x1100, 0x11FF), (0x2E80, 0x9FFF), (0xAC00, 0xD7AF),
              (0xF900, 0xFAFF), (0xFF00, 0xFFEF)]
    extra = {cp for cp in droid.getBestCmap() if cp not in base
             and any(low <= cp <= high for low, high in ranges)}
    existing = base | extra
    letters = {cp for cp in roboto.getBestCmap() if cp <= 0xFFFF and cp not in existing
               and unicodedata.category(chr(cp)).startswith("L")
               and unicodedata.name(chr(cp), "").startswith(("LATIN ", "GREEK ", "CYRILLIC "))}
    with TemporaryDirectory() as temporary:
        folder = Path(temporary)
        main_font, extra_font = folder / "base.ttf", folder / "extra.ttf"
        units = regular["head"].unitsPerEm
        prepare_font(regular, base, units, main_font)
        prepare_font(droid, extra, units, extra_font)
        letter_font = folder / "letters.ttf"
        prepare_font(roboto, letters, units, letter_font)
        merged = Merger().merge([main_font, extra_font, letter_font])
        names = {1: "Resume Fallback", 2: "Regular", 3: "ResumeFallback-Regular",
                 4: "Resume Fallback Regular", 6: "ResumeFallback-Regular",
                 16: "Resume Fallback", 17: "Regular"}
        for record in merged["name"].names:
            if record.nameID in names:
                record.string = names[record.nameID].encode(record.getEncoding())
        merged.recalcTimestamp = False
        merged["head"].modified = merged["head"].created
        result = folder / "merged.ttf"
        merged.save(result)
        args.output.write_bytes(gzip.compress(result.read_bytes(), compresslevel=9, mtime=0))


if __name__ == "__main__":
    main()
