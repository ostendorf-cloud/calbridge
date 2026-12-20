# SPDX-License-Identifier: Elastic-2.0
"""Checks that prose has none of the patterns a script can find in machine-sounding text.

The skill `writing` holds the rules. This check fails on the part of them that a pattern
finds with few false hits: stock words and phrases, fake contrasts, trailing "-ing"
clauses, stacked hedges, punctuation the rules forbid, emojis, formal address in German
and a few shapes of headings and lists. English and German have their own lists.

What is read: Markdown files and the locale files of an app (JSON or YAML below a
directory named `locales`, `i18n` or `lang`). A path with a part `de`, or a file named
`de` or `de-<region>`, is German. Everything else is English.

What is not read inside a file: code blocks, inline code, link targets, HTML tags and
text in double quotes. A quoted text is a quotation, a label or an example of what not
to write. In a locale file the key is not read.

Output: one line per finding with file, line, column, the found text and what to do.
Exit 0 when nothing is found, 1 on a finding, 2 on a usage error. There is no fix mode
on purpose: a pattern marks a sentence that says too little, and only a writer can say
what it should say.

Exemptions:
- A path in EXEMPT_PATHS (a directory prefix, a file or a glob), each with its reason.
- A single line with the marker `wording-ok: <reason>` in a comment. The reason is
  required. A marker without a reason is a finding and exempts nothing.

Skipped without a note: files that are not UTF-8 text, license texts, change logs,
vendored code and generated files that name themselves in their first lines.

The file is the same in every repository of the owner. Only EXEMPT_PATHS differs.

What it cannot catch: a sentence that fits any product, a sentence without a verb, a
list of three that is one item with two fillers, a pair of nouns where one says it, a
closing line that repeats the paragraph, and a second name for the same thing. Those
need a reader.
"""

from __future__ import annotations

import fnmatch
import re
import subprocess
import sys
from collections.abc import Iterable, Sequence
from dataclasses import dataclass
from pathlib import Path

# Paths that are not checked: a file, a directory prefix or a glob. One reason each.
EXEMPT_PATHS: tuple[str, ...] = ()

PROSE_SUFFIXES = frozenset({".md", ".mdx"})
LOCALE_SUFFIXES = frozenset({".json", ".yaml", ".yml"})
LOCALE_DIRECTORIES = frozenset({"locales", "i18n", "lang"})
GERMAN_NAME = re.compile(r"^de(?:[-_][A-Za-z]{2,4})?$")

# A change log is written from commit subjects, a code of conduct is a text of others.
SKIPPED_NAMES = frozenset({"CHANGELOG.md", "CODE_OF_CONDUCT.md"})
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

MARKER = re.compile(r"wording-ok:(.*)$")
COMMENT_CLOSINGS = ("-->", "*/", "}}")
LOCALE_KEY = re.compile(r"""\s*(?:-\s+)?(?:"[^"]*"|'[^']*'|[\w.\-]+)\s*:""")
FENCE = re.compile(r"^\s*(```|~~~)")
HEADING = re.compile(r"^\s{0,3}#{1,6}\s+(.*?)\s*#*\s*$")
FRONT_MATTER_KEY = re.compile(r"^[\w\-]+:\s*")

# Parts of a Markdown line that are not prose. Each match is replaced by spaces, so a
# column still points into the line.
INLINE_CODE = re.compile(r"(`+).*?\1")
NOT_PROSE = (
    INLINE_CODE,
    re.compile(r"\]\([^)]*\)"),
    re.compile(r"https?://\S+"),
    re.compile(r"<[^>\s][^>]*>"),
    re.compile(r"&#?\w+;"),
    re.compile(r"\{[^{}]*\}"),
)
QUOTED = (
    re.compile(r'"[^"]*"'),
    re.compile(r"“[^”]*”"),
    re.compile(r"„[^“”]*[“”]"),
)
ESCAPED_QUOTED = re.compile(r'\\"(?:[^"\\]|\\[^"])*\\"')

EMOJI = re.compile("[\U0001f000-\U0001faff☀-⛿✅✨❌❎❓-❗➕-➗⭐⭕]")


@dataclass(frozen=True)
class Rule:
    """One pattern with the advice that the finding prints."""

    name: str
    pattern: re.Pattern[str]
    advice: str


def words(name: str, advice: str, forms: Sequence[str], flags: int = re.IGNORECASE) -> Rule:
    """A rule that finds whole words or phrases. A form is a regular expression."""
    joined = "|".join(forms)
    return Rule(name, re.compile(rf"(?<![\w\-])(?:{joined})(?![\w\-])", flags), advice)


def shape(name: str, advice: str, pattern: str, flags: int = re.IGNORECASE) -> Rule:
    """A rule that finds a structure with its own regular expression."""
    return Rule(name, re.compile(pattern, flags), advice)


PUNCTUATION: tuple[Rule, ...] = (
    shape("dash", "no dash as punctuation: two sentences, or a comma", r"—|(?<=\S) – (?=\S)"),
    shape("dash", "no hyphen as a dash: two sentences, or a comma", r"(?<=\w) - (?=\w)"),
    shape("semicolon", "no semicolon: two sentences", r"(?<=[\w)]);(?=\s|$)"),
    shape(
        "exclamation",
        "no exclamation mark",
        r"""(?<=[\w)])!(?=\s|$|["'*_)\\])""",
    ),
    shape(
        "inline-header",
        "no list of bold labels with a colon: write sentences, or a table",
        r"^\s*(?:[-*+]|\d+\.)\s+\*\*[^*]+(?::\*\*|\*\*\s*:)",
    ),
    shape(
        "chat",
        "left over from a chat with a model: remove",
        r"oaicite|turn0search|contentReference|utm_source=(?:chatgpt|openai|copilot)",
    ),
)

ENGLISH: tuple[Rule, ...] = (
    words(
        "hype",
        "say what it does, with a value a reader can check",
        (
            r"seamless(?:ly)?",
            r"effortless(?:ly)?",
            r"powerful",
            r"blazing(?:ly)?(?:[ -]fast)?",
            r"lightning[ -]fast",
            r"cutting[ -]edge",
            r"state[ -]of[ -]the[ -]art",
            r"next[ -]gen(?:eration)?",
            r"world[ -]class",
            r"best[ -]in[ -]class",
            r"industry[ -]leading",
            r"enterprise[ -]grade",
            r"game[ -]chang(?:er|ers|ing)",
            r"revolutionary",
            r"revolutioniz(?:e|es|ed|ing)",
            r"groundbreaking",
            r"innovative",
            r"transformative",
            r"supercharg(?:e|es|ed|ing)",
            r"unleash(?:es|ed|ing)?",
            r"empower(?:s|ed|ing)?",
            r"elevat(?:e|es|ed|ing)",
            r"robust",
            r"comprehensive",
            r"holistic",
            r"ever[ -]evolving",
            r"fast[ -]paced",
            r"take(?:s)? .{1,30} to the next level",
            r"look no further",
            r"say goodbye to",
            r"peace of mind",
        ),
    ),
    words(
        "stock-word",
        "a word models overuse: use the plain word (use, show, important, many)",
        (
            r"delv(?:e|es|ed|ing)",
            r"leverag(?:e|es|ed|ing)",
            r"utiliz(?:e|es|ed|ing|ation)",
            r"streamlin(?:e|es|ed|ing)",
            r"foster(?:s|ed|ing)?",
            r"showcas(?:e|es|ed|ing)",
            r"bolster(?:s|ed|ing)?",
            r"garner(?:s|ed|ing)?",
            r"tapestry",
            r"testament",
            r"pivotal",
            r"crucial(?:ly)?",
            r"paramount",
            r"meticulous(?:ly)?",
            r"intricate",
            r"vibrant",
            r"multifaceted",
            r"myriad",
            r"plethora",
            r"deep dive",
            r"harness(?:es|ed|ing)? the",
        ),
    ),
    words(
        "condescending",
        "the step is not easy for every reader: remove the word",
        (r"simply", r"easily", r"obviously", r"of course"),
    ),
    words(
        "intensifier",
        "remove it, or give the number it stands for",
        (
            r"very",
            r"extremely",
            r"incredibly",
            r"truly",
            r"genuinely",
            r"honestly",
            r"literally",
            r"absolutely",
            r"highly",
            r"deeply",
            r"significantly",
            r"dramatically",
            r"basically",
            r"essentially",
            r"fundamentally",
            r"inherently",
        ),
    ),
    words(
        "filler",
        "remove the phrase and start with the point",
        (
            r"in order to",
            r"it(?:'s| is) (?:worth|important to) (?:not(?:e|ing)|mention(?:ing)?|remember)",
            r"it should be noted",
            r"please note",
            r"at its core",
            r"at the end of the day",
            r"when it comes to",
            r"in today's",
            r"in a world where",
            r"in the (?:world|realm|landscape|age|era) of",
            r"due to the fact that",
            r"the fact that",
            r"needless to say",
            r"it goes without saying",
            r"that being said",
            r"with that in mind",
            r"in terms of",
            r"a (?:wide|broad|vast) (?:range|variety|array) of",
            r"whether you(?:'re| are)",
            r"feel free to",
            r"let's",
            r"let me",
            r"here'?s (?:the thing|the deal|what|why|how)",
            r"div(?:e|es|ing) in(?:to)?",
        ),
    ),
    words(
        "summary",
        "the text above said it: end on the last fact or the next step",
        (
            r"in conclusion",
            r"in summary",
            r"to sum up",
            r"to summarize",
            r"all in all",
            r"all things considered",
            r"key takeaways?",
            r"final thoughts",
        ),
    ),
    words(
        "connective",
        "start with the next fact, or use and, but, so",
        (
            r"(?:Moreover|Furthermore|Additionally|Consequently|Notably|Importantly"
            r"|Interestingly|Ultimately|Overall|Indeed|In essence),",
        ),
        flags=0,
    ),
    words(
        "fake-contrast",
        "nobody claimed the first half: state the second half alone",
        (
            r"not (?:just|only|merely) [^.!?]{1,80}?\bbut",
            r"isn'?t (?:just|only|merely)",
            r"more than just",
            r"(?:it|this|that)(?:'s| is)(?: not|n't)\b[^.!?]{2,60}[.,] (?:it|this|that)(?:'s| is)",
            r"isn't\b[^.!?]{2,60}[.,] (?:it|this|that)(?:'s| is)",
        ),
    ),
    words(
        "copula",
        'say "is" or "has"',
        (
            r"serv(?:e|es|ing) as an?",
            r"stand(?:s|ing)? as an?",
            r"boast(?:s|ed|ing)?",
            r"play(?:s|ed|ing)? an? (?:\w+ )?role",
        ),
    ),
    shape(
        "ing-tail",
        'a clause that claims an effect: write a second sentence, or "so" and the effect',
        r", (?:highlighting|underscoring|emphasizing|showcasing|ensuring|reflecting"
        r"|demonstrating|enabling|allowing|making|providing|offering|giving|helping"
        r"|reducing|improving|saving|empowering|streamlining)\b",
    ),
    words(
        "attribution",
        "name the source with a link, or remove the claim",
        (
            r"studies (?:show|suggest|have shown)",
            r"research (?:shows|suggests|has shown)",
            r"experts (?:agree|say|argue|recommend)",
            r"industry (?:reports|experts|leaders)",
            r"widely (?:regarded|used|adopted|recognized|considered|known)",
            r"trusted by",
        ),
    ),
    words(
        "hedge",
        "one hedge at most: say what happens and when",
        (
            r"(?:may|might|could|can) (?:potentially|possibly|perhaps)",
            r"may or may not",
            r"can help (?:to|you)",
            r"helps? to",
        ),
    ),
    words(
        "reveal",
        "no setup before the point: write one plain sentence",
        (
            r"the (?:best part|catch|kicker|bottom line|takeaway|upshot|twist|truth|reality"
            r"|secret|trick|good news|bad news|result)(?::|\?)(?= \S)",
        ),
    ),
    words(
        "chat",
        "left over from a chat with a model: remove",
        (
            r"I hope this helps",
            r"let me know if",
            r"as an AI",
            r"great question",
            r"happy to help",
            r"you'?re absolutely right",
        ),
    ),
)

GERMAN: tuple[Rule, ...] = (
    words(
        "hype",
        "sag, was es tut, mit einem Wert, den man prüfen kann",
        (
            r"nahtlos\w*",
            r"mühelos\w*",
            r"revolution(?:är\w*|ier\w*)",
            r"bahnbrechend\w*",
            r"innovativ\w*",
            r"leistungsstark\w*",
            r"hochmodern\w*",
            r"modernste\w*",
            r"zukunftssicher\w*",
            r"erstklassig\w*",
            r"game-?changer\w*",
            r"ganzheitlich\w*",
            r"umfassend\w*",
            r"robust\w*",
            r"blitzschnell\w*",
            r"kinderleicht\w*",
            r"einzigartig\w*",
            r"entfessel\w+",
            r"(?:auf das|aufs) nächste (?:Level|Niveau)",
            r"im Handumdrehen",
            r"vielfältige Möglichkeiten",
            r"integrale\w* Bestandteil\w*",
        ),
    ),
    words(
        "condescending",
        "der Schritt ist nicht für jeden einfach: streich das Wort",
        (r"ganz einfach", r"einfach nur", r"selbstverständlich", r"natürlich", r"spielend"),
    ),
    words(
        "intensifier",
        "streich es, oder nenne die Zahl, für die es steht",
        (
            r"sehr",
            r"extrem",
            r"äußerst",
            r"unglaublich",
            r"enorm",
            r"maßgeblich",
            r"signifikant",
            r"erheblich",
            r"grundlegend",
            r"im Grunde",
        ),
    ),
    words(
        "filler",
        "streich die Wendung und beginne mit der Aussage",
        (
            r"es ist wichtig,? zu (?:beachten|wissen|erwähnen)",
            r"es sei darauf hingewiesen",
            r"bitte beachte",
            r"in der heutigen",
            r"heutzutage",
            r"im Kern",
            r"am Ende des Tages",
            r"wenn es um .{1,40} geht",
            r"eine (?:Vielzahl|Fülle|breite Palette) (?:von|an)",
            r"grundsätzlich gilt",
            r"nicht zuletzt",
            r"spiel\w* eine \w+ Rolle",
            r"zeichne\w* sich .{1,40} aus",
            r"lass(?:t)? uns",
            r"tauch\w* (?:tief(?:er)? )?(?:in .{1,30} )?ein",
        ),
    ),
    words(
        "summary",
        "der Text darüber sagt es schon: ende mit der letzten Tatsache oder dem nächsten Schritt",
        (
            r"zusammenfassend",
            r"abschließend",
            r"alles in allem",
            r"letztendlich",
            r"schlussendlich",
            r"unterm Strich",
        ),
    ),
    words(
        "connective",
        "beginne mit der nächsten Tatsache, oder nimm und, aber, also",
        (r"Darüber hinaus", r"Des Weiteren", r"Ferner", r"Zudem", r"Überdies"),
        flags=0,
    ),
    words(
        "fake-contrast",
        "die erste Hälfte hat niemand behauptet: schreib nur die zweite",
        (r"nicht (?:nur|bloß|allein) [^.!?]{1,80}?\bsondern", r"mehr als nur"),
    ),
    words(
        "translated",
        "wörtlich aus dem Englischen: ist sinnvoll, ergibt Sinn, 2026 ohne in",
        (r"mach\w* (?:\w+ )?Sinn", r"Sinn (?:macht|machen)", r"in (?:19|20)\d\d"),
    ),
    words(
        "attribution",
        "nenne die Quelle mit Link, oder streich die Behauptung",
        (
            r"Studien (?:zeigen|belegen)",
            r"Experten (?:sagen|empfehlen|sind sich einig)",
            r"weit verbreitet\w*",
        ),
    ),
    words(
        "hedge",
        "höchstens eine Einschränkung: sag, was wann passiert",
        (
            r"(?:kann|könnte|können|könnten) "
            r"(?:möglicherweise|eventuell|unter Umständen|vielleicht)",
        ),
    ),
    words(
        "chat",
        "Rest aus einem Chat mit einem Modell: streichen",
        (r"Ich hoffe,? das hilft", r"Gerne geschehen", r"Gute Frage"),
    ),
)

# German addresses the reader as "du". A capital "Sie" or "Ihr" inside a sentence is formal.
FORMAL = re.compile(r"(?<![\w\-])(?:Sie|Ihnen|Ihre[mnrs]?|Ihr)(?![\w\-])")
FORMAL_ADVICE = 'sprich die Leserin mit "du" an'
SENTENCE_STARTS = ".!?:|(*#>„“\"'"

TITLE_SMALL = frozenset(
    {"a", "an", "and", "as", "at", "but", "by", "for", "from", "in", "into", "is", "nor"}
    | {"of", "on", "or", "the", "to", "up", "via", "vs", "with"}
)
HEADING_END = re.compile(r"[.:!;,]$")
WORD = re.compile(r"[A-Za-z][A-Za-z'\-]*")


def title_case(heading: str) -> bool:
    """True when a heading of four or more words capitalizes every longer word."""
    found = WORD.findall(heading)
    if len(found) < 4:
        return False
    longer = [word for word in found[1:] if word.lower() not in TITLE_SMALL and len(word) > 3]
    return len(longer) >= 3 and all(w[0].isupper() and not w.isupper() for w in longer)


def blank(pattern: re.Pattern[str], line: str) -> str:
    """Replaces every match with spaces of the same length."""
    return pattern.sub(lambda match: " " * len(match.group(0)), line)


def blank_comments(line: str) -> str:
    """Replaces every HTML comment of the line with spaces, an unclosed one to the end."""
    start = line.find("<!--")
    while start != -1:
        end = line.find("-->", start + 4)
        end = len(line) if end == -1 else end + 3
        line = line[:start] + " " * (end - start) + line[end:]
        start = line.find("<!--", end)
    return line


def prose_of(line: str, locale: bool) -> str:
    """The line with everything that is not prose replaced by spaces."""
    line = blank_comments(line)
    for pattern in NOT_PROSE:
        line = blank(pattern, line)
    if locale:
        return blank(ESCAPED_QUOTED, line)
    for pattern in QUOTED:
        line = blank(pattern, line)
    return line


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


def marker_without_reason(line: str) -> bool:
    """True when the line has an exemption marker without a reason."""
    reason = reason_of(line)
    return reason is not None and not re.search(r"[A-Za-z]{3}", reason)


def formal_address(text: str) -> list[tuple[int, str, str]]:
    """Capital "Sie" and "Ihr" that do not start a sentence."""
    found = []
    for match in FORMAL.finditer(text):
        before = text[: match.start()].rstrip()
        if before and before[-1] not in SENTENCE_STARTS and not before.endswith(("-", "+")):
            found.append((match.start() + 1, match.group(0), FORMAL_ADVICE))
    return found


def find_in_line(
    line: str, german: bool = False, locale: bool = False, readme: bool = False
) -> list[tuple[int, str, str]]:
    """Returns (column, found, advice) for each pattern in one line of prose."""
    if MARKER.search(line) and not marker_without_reason(line):
        return []
    found = []
    for match in EMOJI.finditer(blank(INLINE_CODE, line)):
        in_readme_head = readme and (
            line.lstrip().startswith("#") or line[: match.start()].endswith("[")
        )
        if not in_readme_head:
            found.append((match.start() + 1, match.group(0), "no emoji"))
    text = prose_of(line, locale)
    rules = PUNCTUATION + (GERMAN if german else ENGLISH)
    for rule in rules:
        for match in rule.pattern.finditer(text):
            found.append((match.start() + 1, match.group(0).strip(), rule.advice))
    if german:
        found.extend(formal_address(text))
    heading = None if locale else HEADING.match(line)
    if heading is not None:
        title = prose_of(heading.group(1), locale=False).strip()
        column = heading.start(1) + 1
        if HEADING_END.search(title):
            found.append((column, title, "no punctuation at the end of a heading"))
        if not german and title_case(title):
            found.append((column, title, "sentence case in a heading"))
    return sorted(found)


def exempt(path: str) -> bool:
    """True when the path is in EXEMPT_PATHS."""
    for entry in EXEMPT_PATHS:
        if any(char in entry for char in "*?["):
            if fnmatch.fnmatchcase(path, entry):
                return True
        elif path == entry or path.startswith(entry.rstrip("/") + "/"):
            return True
    return False


def is_locale(path: str) -> bool:
    """True for a file that holds the texts of an interface."""
    parts = path.split("/")
    suffix = Path(parts[-1]).suffix
    return suffix in LOCALE_SUFFIXES and bool(LOCALE_DIRECTORIES.intersection(parts[:-1]))


def is_prose(path: str) -> bool:
    """True for a file whose text a person reads: Markdown and locale files."""
    return Path(path).suffix in PROSE_SUFFIXES or is_locale(path)


def is_german(path: str) -> bool:
    """True when a directory or the file name marks the text as German."""
    parts = path.split("/")
    stem = parts[-1].split(".")[0]
    return "de" in parts[:-1] or GERMAN_NAME.match(stem) is not None


def skipped(path: str, text: str) -> bool:
    """True for files that are never checked: license texts, change logs, generated files."""
    parts = path.split("/")
    if parts[-1] in SKIPPED_NAMES or LICENSE_NAMES.match(parts[-1]):
        return True
    if SKIPPED_DIRECTORIES.intersection(parts[:-1]):
        return True
    return bool(GENERATED.search("\n".join(text.splitlines()[:HEAD_LINES])))


def prose_lines(path: str, text: str) -> list[tuple[int, int, str]]:
    """Returns (line number, offset, text) for each line that holds prose.

    A Markdown file loses its code blocks and the keys of its front matter. A locale file
    loses its keys.
    """
    lines = text.splitlines()
    result = []
    if is_locale(path):
        for number, line in enumerate(lines, start=1):
            key = LOCALE_KEY.match(line)
            offset = key.end() if key else 0
            result.append((number, offset, line[offset:]))
        return result
    fence = None
    front_matter = bool(lines) and lines[0].strip() == "---"
    for number, line in enumerate(lines, start=1):
        if front_matter:
            if number > 1 and line.strip() == "---":
                front_matter = False
                continue
            key = FRONT_MATTER_KEY.match(line)
            if key:
                result.append((number, key.end(), line[key.end() :]))
            continue
        marker = FENCE.match(line)
        if marker and fence is None:
            fence = marker.group(1)
            continue
        if fence is not None:
            if marker and marker.group(1) == fence:
                fence = None
            continue
        result.append((number, 0, line))
    return result


def scan_text(path: str, text: str) -> list[str]:
    """Returns one message per finding in the text of one file."""
    problems = []
    german, locale = is_german(path), is_locale(path)
    readme = path.split("/")[-1].lower() == "readme.md"
    for number, offset, line in prose_lines(path, text):
        if marker_without_reason(line):
            problems.append(f"{path}:{number}: wording-ok needs a reason")
        for column, found, advice in find_in_line(line, german, locale, readme):
            problems.append(f'{path}:{number}:{column + offset}: "{found}": {advice}')
    return problems


def scan(root: Path, files: Iterable[str]) -> tuple[list[str], int]:
    """Returns the findings and the number of files that were read."""
    problems: list[str] = []
    read = 0
    for path in files:
        if not is_prose(path) or exempt(path):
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
        print("usage: check_wording.py", file=sys.stderr)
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
            f"{len(problems)} finding(s). Rewrite the sentence: the skill writing says how."
            " Leave a quotation or a name and mark its line with `wording-ok: <reason>`.",
            file=sys.stderr,
        )
        return 1
    print(f"{read} file(s) have no pattern of the wording check")
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
