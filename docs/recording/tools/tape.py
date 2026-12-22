"""Expands a tape's mouse lines into what VHS can type, and writes the result.

VHS has no mouse, but Claude Code reads SGR mouse reports from the terminal, so
typing one at full speed is a click. A tape can say:

  Click COL ROW           press and release the left button on that cell
  Scroll up|down COL ROW [N]   turn the wheel N notches (default 1) over that cell

Cells count from 1, top left, inside the padding. Every other line is copied.

Usage: python3 -I tape.py IN OUT
"""

import sys

ESC = "\x1b"


def typed(seq):
    # Typed at 0ms the report arrives in one read, so it's taken as a click
    # rather than as keys for the prompt box.
    return f"Type@0ms `{seq}`\n"


def expand(line):
    words = line.split()
    if not words:
        return line
    if words[0] == "Click" and len(words) == 3:
        col, row = int(words[1]), int(words[2])
        return typed(f"{ESC}[<0;{col};{row}M{ESC}[<0;{col};{row}m")
    if words[0] == "Scroll" and len(words) in (4, 5):
        button = {"up": 64, "down": 65}[words[1]]
        col, row = int(words[2]), int(words[3])
        notches = int(words[4]) if len(words) == 5 else 1
        return typed(f"{ESC}[<{button};{col};{row}M" * notches)
    return line


def main():
    src, dst = sys.argv[1], sys.argv[2]
    with open(src, encoding="utf-8") as f:
        lines = f.readlines()
    with open(dst, "w", encoding="utf-8") as f:
        f.writelines(expand(line) for line in lines)


if __name__ == "__main__":
    main()
