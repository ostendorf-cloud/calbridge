# SPDX-License-Identifier: Elastic-2.0
"""Checks that English text uses American spelling.

The table BRITISH maps a British form to its American form. Each stem is expanded with
its inflections (-s, -ed, -ing, -ation, -er and more). The text is split into words and
into the parts of an identifier (camelCase, snake_case, kebab-case), so a name such as
`LicenceSection` is found too.

Output: one line per finding with file, line, column, the found form and the suggested
form. Exit 0 when nothing is found, 1 on a finding, 2 on a usage error. There is no fix
mode on purpose: a person or an agent edits each place and judges whether the word names
an interface (an API field, a configuration key, a third party name) that must stay.

Exemptions:
- A path in EXEMPT_PATHS (a directory prefix, a file or a glob), each with its reason.
- A single line with the marker `spelling-ok: <reason>` in a comment. The reason is
  required. A marker without a reason is a finding and exempts nothing.

In a JSON file the key at the start of a line is not checked, because JSON has no comment
for a marker and a key is an interface (an i18n key, a setting). Its value is checked.
For the same reason the key in a call like `t('some.key')` is not checked.

Skipped without a note: files that are not UTF-8 text, lockfiles, license texts, vendored
code and generated files that name themselves in their first lines.

The file is the same in every repository of the owner. Only EXEMPT_PATHS differs.

What it cannot catch: a British word that is not in the table, an identifier written
without a case or separator boundary, and a wrong word that is a correct American word.
"""

from __future__ import annotations

import fnmatch
import re
import subprocess
import sys
from collections.abc import Iterable, Sequence
from pathlib import Path

# Paths that are not checked: a file, a directory prefix or a glob. One reason each.
EXEMPT_PATHS: tuple[str, ...] = (
    "docs/de/",  # German pages
    "CHANGELOG.md",  # history written by the releases, never edited
    "apps/*/i18n/locales/de-*",  # German locale files
    "scripts/check_spelling.py",  # holds the table of British forms
    "tests/test_check_spelling.py",  # holds British forms as test data
)

SKIPPED_NAMES = frozenset(
    {
        "pnpm-lock.yaml",
        "package-lock.json",
        "yarn.lock",
        "go.sum",
        "uv.lock",
        "poetry.lock",
        "Cargo.lock",
        "Gemfile.lock",
    }
)
SKIPPED_DIRECTORIES = frozenset({"node_modules", "vendor", ".output", ".nuxt"})
LICENSE_NAMES = re.compile(
    r"^(licen[cs]e|copying|notice|unlicense)(\.[a-z]+)?$",
    re.IGNORECASE,
)
GENERATED = re.compile(
    r"code generated|do not edit|@generated|auto-?generated",
    re.IGNORECASE,
)
HEAD_LINES = 5

MARKER = re.compile(r"spelling-ok:(.*)$")
COMMENT_CLOSINGS = ("-->", "*/", "}}")
JSON_KEY = re.compile(r'\s*"[^"]*"\s*:')
# The key in a call such as t('catalogue.title'): an i18n key is an interface.
I18N_KEY = re.compile(r"""\$?\b(?:t|te|tm|rt)\(\s*(['"`])[\w.\-]*\1""")
# A function of the expressions of GitHub Actions: a third party name.
ACTIONS_FUNCTION = re.compile(r"\bcancelled\(\)")
WORD = re.compile(r"[A-Z]+(?![a-z])|[A-Z]?[a-z]+")

# Suffix pairs (British, American) that follow a stem.
NONE = (("", ""),)
PLURAL = (("", ""), ("s", "s"))
OUR = tuple(
    (s, s)
    for s in (
        *("", "s", "ed", "ing", "er", "ers", "ful", "less", "ly", "able", "ably"),
        *("ite", "ites", "al", "ally", "ist", "ists", "y", "hood", "hoods", "ary"),
    )
)
ISE_ENDINGS = ("e", "es", "ed", "ing", "ation", "ations")
ISE_ENDINGS += ("er", "ers", "able", "ability")
ISE = tuple((s, s) for s in ISE_ENDINGS)
YSE = tuple((s, s) for s in ("e", "ed", "ing", "er", "ers"))
LL = tuple((s, s) for s in ("ed", "ing", "er", "ers"))
VERB = tuple((s, s) for s in ("", "s", "ed", "ing"))
COUNSEL = tuple((s, s) for s in ("or", "ors", "ed", "ing"))

OUR_STEMS = (
    ("colour", "color"),
    ("favour", "favor"),
    ("honour", "honor"),
    ("behaviour", "behavior"),
    ("labour", "labor"),
    ("neighbour", "neighbor"),
    ("flavour", "flavor"),
    ("harbour", "harbor"),
    ("humour", "humor"),
    ("rumour", "rumor"),
    ("savour", "savor"),
    ("vapour", "vapor"),
    ("armour", "armor"),
    ("odour", "odor"),
    ("endeavour", "endeavor"),
    ("rigour", "rigor"),
    ("vigour", "vigor"),
    ("clamour", "clamor"),
    ("glamour", "glamor"),
    ("parlour", "parlor"),
    ("splendour", "splendor"),
    ("fervour", "fervor"),
    ("candour", "candor"),
    ("demeanour", "demeanor"),
)

ISE_STEMS = (
    ("organis", "organiz"),
    ("recognis", "recogniz"),
    ("summaris", "summariz"),
    ("optimis", "optimiz"),
    ("normalis", "normaliz"),
    ("initialis", "initializ"),
    ("serialis", "serializ"),
    ("deserialis", "deserializ"),
    ("customis", "customiz"),
    ("authoris", "authoriz"),
    ("synchronis", "synchroniz"),
    ("visualis", "visualiz"),
    ("minimis", "minimiz"),
    ("maximis", "maximiz"),
    ("utilis", "utiliz"),
    ("prioritis", "prioritiz"),
    ("finalis", "finaliz"),
    ("localis", "localiz"),
    ("categoris", "categoriz"),
    ("characteris", "characteriz"),
    ("realis", "realiz"),
    ("specialis", "specializ"),
    ("standardis", "standardiz"),
    ("generalis", "generaliz"),
    ("centralis", "centraliz"),
    ("sanitis", "sanitiz"),
    ("capitalis", "capitaliz"),
    ("materialis", "materializ"),
    ("memoris", "memoriz"),
    ("penalis", "penaliz"),
    ("randomis", "randomiz"),
    ("apologis", "apologiz"),
    ("criticis", "criticiz"),
    ("equalis", "equaliz"),
    ("harmonis", "harmoniz"),
    ("legalis", "legaliz"),
    ("mobilis", "mobiliz"),
    ("modernis", "moderniz"),
    ("neutralis", "neutraliz"),
    ("personalis", "personaliz"),
    ("revolutionis", "revolutioniz"),
    ("stabilis", "stabiliz"),
    ("symbolis", "symboliz"),
    ("tokenis", "tokeniz"),
    ("virtualis", "virtualiz"),
    ("containeris", "containeriz"),
    ("parameteris", "parameteriz"),
    ("anonymis", "anonymiz"),
    ("pseudonymis", "pseudonymiz"),
    ("fertilis", "fertiliz"),
    ("civilis", "civiliz"),
    ("formalis", "formaliz"),
    ("hospitalis", "hospitaliz"),
    ("immunis", "immuniz"),
    ("monopolis", "monopoliz"),
    ("nationalis", "nationaliz"),
    ("polaris", "polariz"),
    ("popularis", "populariz"),
    ("privatis", "privatiz"),
    ("rationalis", "rationaliz"),
    ("socialis", "socializ"),
    ("itemis", "itemiz"),
    ("vandalis", "vandaliz"),
    ("verbalis", "verbaliz"),
    ("emphasis", "emphasiz"),
    ("energis", "energiz"),
    ("federalis", "federaliz"),
    ("mechanis", "mechaniz"),
    ("moralis", "moraliz"),
    ("radicalis", "radicaliz"),
    ("terroris", "terroriz"),
    ("theoris", "theoriz"),
    ("vocalis", "vocaliz"),
    ("pressuris", "pressuriz"),
    ("plagiaris", "plagiariz"),
    ("sympathis", "sympathiz"),
    ("sensitis", "sensitiz"),
    ("familiaris", "familiariz"),
    ("industrialis", "industrializ"),
    ("internationalis", "internationaliz"),
    ("magnetis", "magnetiz"),
    ("metabolis", "metaboliz"),
    ("miniaturis", "miniaturiz"),
    ("stigmatis", "stigmatiz"),
    ("tranquillis", "tranquiliz"),
    ("urbanis", "urbaniz"),
    ("digitis", "digitiz"),
    ("fantasis", "fantasiz"),
    ("hypothesis", "hypothesiz"),
    ("jeopardis", "jeopardiz"),
    ("subsidis", "subsidiz"),
    ("unionis", "unioniz"),
)

# (British stem, American stem, suffix pairs).
STEMS: tuple[tuple[str, str, tuple[tuple[str, str], ...]], ...] = (
    *((british, american, OUR) for british, american in OUR_STEMS),
    *((british, american, ISE) for british, american in ISE_STEMS),
    # -yse
    ("analys", "analyz", YSE),
    ("paralys", "paralyz", YSE),
    ("catalys", "catalyz", YSE),
    ("hydrolys", "hydrolyz", YSE),
    # -re
    ("centre", "center", (*PLURAL, ("d", "ed"))),
    ("centring", "centering", NONE),
    ("metre", "meter", PLURAL),
    ("litre", "liter", PLURAL),
    ("fibre", "fiber", PLURAL),
    ("theatre", "theater", PLURAL),
    ("calibre", "caliber", PLURAL),
    ("spectre", "specter", PLURAL),
    # doubled l
    ("cancell", "cancel", LL),
    ("modell", "model", LL),
    ("labell", "label", LL),
    ("travell", "travel", LL),
    ("signall", "signal", LL),
    ("levell", "level", LL),
    ("fuell", "fuel", LL),
    ("channell", "channel", LL),
    ("marshall", "marshal", LL),
    ("tunnell", "tunnel", LL),
    ("totall", "total", LL),
    ("quarrell", "quarrel", LL),
    ("pencill", "pencil", LL),
    ("counsell", "counsel", COUNSEL),
    ("fulfil", "fulfill", (("", ""), ("s", "s"), ("ment", "ment"))),
    ("enrol", "enroll", (("", ""), ("s", "s"), ("ment", "ment"))),
    ("instalment", "installment", PLURAL),
    ("skilful", "skillful", NONE),
    ("wilful", "willful", (("", ""), ("ly", "ly"))),
    ("jewellery", "jewelry", NONE),
    ("jeweller", "jeweler", PLURAL),
    # -ce
    ("licence", "license", PLURAL),
    ("licencing", "licensing", NONE),
    ("licenced", "licensed", NONE),
    ("defence", "defense", PLURAL),
    ("offence", "offense", PLURAL),
    ("pretence", "pretense", PLURAL),
    ("practise", "practice", NONE),
    ("practises", "practices", NONE),
    ("practised", "practiced", NONE),
    ("practising", "practicing", NONE),
    # other
    ("catalogue", "catalog", PLURAL),
    ("catalogued", "cataloged", NONE),
    ("cataloguing", "cataloging", NONE),
    ("programme", "program", PLURAL),
    ("artefact", "artifact", PLURAL),
    ("grey", "gray", (*VERB, ("er", "er"), ("est", "est"), ("scale", "scale"))),
    ("aluminium", "aluminum", NONE),
    ("sceptic", "skeptic", (("", ""), ("s", "s"), ("al", "al"), ("ism", "ism"))),
    ("mould", "mold", VERB),
    ("plough", "plow", VERB),
    ("tyre", "tire", PLURAL),
    ("kerb", "curb", PLURAL),
    ("cheque", "check", PLURAL),
    ("ageing", "aging", NONE),
    ("judgement", "judgment", PLURAL),
    ("acknowledgement", "acknowledgment", PLURAL),
    ("learnt", "learned", NONE),
    ("whilst", "while", NONE),
    ("amongst", "among", NONE),
    ("maths", "math", NONE),
    ("enquire", "inquire", (("", ""), ("s", "s"), ("d", "d"))),
    ("enquiring", "inquiring", NONE),
    ("enquiry", "inquiry", NONE),
    ("enquiries", "inquiries", NONE),
    ("focussed", "focused", NONE),
    ("focussing", "focusing", NONE),
    ("manoeuvre", "maneuver", PLURAL),
    ("encyclopaedia", "encyclopedia", PLURAL),
    ("paediatric", "pediatric", NONE),
    ("anaemia", "anemia", NONE),
    ("diarrhoea", "diarrhea", NONE),
    ("foetus", "fetus", NONE),
    ("oestrogen", "estrogen", NONE),
    ("sulphur", "sulfur", NONE),
    ("storey", "story", NONE),
    ("storeys", "stories", NONE),
    ("pyjamas", "pajamas", NONE),
    ("cosy", "cozy", NONE),
    ("moustache", "mustache", PLURAL),
    ("smoulder", "smolder", VERB),
)


def expand() -> dict[str, str]:
    """Returns the table of single British words (lower case) to their American form."""
    table: dict[str, str] = {}
    for british, american, suffixes in STEMS:
        for b_suffix, a_suffix in suffixes:
            key, value = british + b_suffix, american + a_suffix
            if key != value:
                table[key] = value
    return table


BRITISH: dict[str, str] = expand()


def match_case(word: str, suggestion: str) -> str:
    """Gives the suggestion the case pattern of the found word."""
    if len(word) > 1 and word.isupper():
        return suggestion.upper()
    if word[:1].isupper():
        return suggestion[:1].upper() + suggestion[1:]
    return suggestion


def reason_of(line: str) -> str | None:
    """Returns the reason of an exemption marker, None without a marker."""
    marker = MARKER.search(line)
    if marker is None:
        return None
    reason = marker.group(1).strip()
    for closing in COMMENT_CLOSINGS:
        if reason.endswith(closing):
            reason = reason[: -len(closing)].strip()
    return reason


def find_in_line(line: str) -> list[tuple[int, str, str]]:
    """Returns (column, found, suggested) for each British word, identifiers included."""
    if MARKER.search(line) and not marker_without_reason(line):
        return []
    line = I18N_KEY.sub(lambda match: " " * len(match.group(0)), line)
    line = ACTIONS_FUNCTION.sub(lambda match: " " * len(match.group(0)), line)
    found = []
    for match in WORD.finditer(line):
        word = match.group(0)
        suggestion = BRITISH.get(word.lower())
        if suggestion is not None:
            found.append((match.start() + 1, word, match_case(word, suggestion)))
    return found


def marker_without_reason(line: str) -> bool:
    """True when the line has an exemption marker without a reason."""
    reason = reason_of(line)
    return reason is not None and not re.search(r"[A-Za-z]{3}", reason)


def exempt(path: str) -> bool:
    """True when the path is in EXEMPT_PATHS."""
    for entry in EXEMPT_PATHS:
        if any(char in entry for char in "*?["):
            if fnmatch.fnmatchcase(path, entry):
                return True
        elif path == entry or path.startswith(entry.rstrip("/") + "/"):
            return True
    return False


def skipped(path: str, text: str) -> bool:
    """True for files that are never checked: lockfiles, license texts, generated files."""
    parts = path.split("/")
    if parts[-1] in SKIPPED_NAMES or LICENSE_NAMES.match(parts[-1]):
        return True
    if SKIPPED_DIRECTORIES.intersection(parts[:-1]):
        return True
    return bool(GENERATED.search("\n".join(text.splitlines()[:HEAD_LINES])))


def scan_text(path: str, text: str) -> list[str]:
    """Returns one message per finding in the text of one file."""
    problems = []
    for number, line in enumerate(text.splitlines(), start=1):
        if marker_without_reason(line):
            problems.append(f"{path}:{number}: spelling-ok needs a reason")
        offset = 0
        if path.endswith(".json"):
            key = JSON_KEY.match(line)
            offset = key.end() if key else 0
        for column, found, suggestion in find_in_line(line[offset:]):
            column += offset
            problems.append(f'{path}:{number}:{column}: "{found}" -> "{suggestion}"')
    return problems


def scan(root: Path, files: Iterable[str]) -> tuple[list[str], int]:
    """Returns the findings and the number of files that were read."""
    problems: list[str] = []
    read = 0
    for path in files:
        if exempt(path):
            continue
        try:
            text = (root / path).read_text(encoding="utf-8")
        except OSError, UnicodeDecodeError:
            continue
        if skipped(path, text):
            continue
        read += 1
        problems.extend(scan_text(path, text))
    return problems, read


def listed_files(root: Path) -> list[str]:
    """Tracked files and new files that are not ignored, as git lists them."""
    result = subprocess.run(
        ["git", "ls-files", "-z", "--cached", "--others", "--exclude-standard"],
        cwd=root,
        check=True,
        capture_output=True,
    )
    names = result.stdout.decode("utf-8").split("\0")
    return sorted({name for name in names if name and (root / name).is_file()})


def main(argv: Sequence[str], root: Path | None = None) -> int:
    if argv:
        print("usage: check_spelling.py", file=sys.stderr)
        return 2
    base = Path(__file__).resolve().parent.parent if root is None else root
    problems, read = scan(base, listed_files(base))
    if read == 0:
        print("no file was read, nothing was checked", file=sys.stderr)
        return 1
    if problems:
        for problem in problems:
            print(problem, file=sys.stderr)
        print(
            f"{len(problems)} finding(s). Use the American form. Leave a name that is an"
            " interface and mark its line with `spelling-ok: <reason>`.",
            file=sys.stderr,
        )
        return 1
    print(f"{read} file(s) use American spelling")
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
