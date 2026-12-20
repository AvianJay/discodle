"""Compile the offline Daqian lexicon. Not needed to build or run the app."""

import hashlib
import math
from pathlib import Path
from struct import pack
from urllib.request import urlopen


REV = "154a5537b6e22cafc057d2f3b00674662d261b5c"
BASE = f"https://raw.githubusercontent.com/openvanilla/McBopomofo/{REV}"
ASSETS = Path(__file__).resolve().parents[1] / "assets"
TONES = "ˉˊˇˋ˙"
DIGESTS = {
    "LICENSE.txt": "72ed32193b0c629def66df63791b2fb125946b593a3251380e6b949488f47b72",
    "BPMFBase.txt": "0acea11158afb2d4bf6e81729b427c3807c377c9656f6438221ac510ccae29bd",
    "BPMFMappings.txt": "ce9336fa2a7ecc766ce294752c3843639b293be183f443f25a1ad0ea2ad6fea9",
    "phrase.occ": "a16fb2136770b8430d338573b528c63c8798bbf21373dfd6c8f9ea88ad6d0ca3",
    "heterophony1.list": "dd56ab4cdfc2980dcb239d3a1bf20d0017cffe49276bf06b4fd33d696942fcd5",
}


def source(name):
    prefix = "" if name == "LICENSE.txt" else "Source/Data/"
    with urlopen(f"{BASE}/{prefix}{name}", timeout=45) as response:
        data = response.read()
    if hashlib.sha256(data).hexdigest() != DIGESTS[name]:
        raise ValueError(f"Unexpected source digest: {name}")
    return data.decode("utf-8")


def rows(name):
    for line in source(name).splitlines():
        if line and not line.startswith("#"):
            yield line.split()


def reading(s):
    tone = TONES.index(s[-1]) + 1 if s[-1] in TONES else 1
    return s.rstrip(TONES), tone


def generate():
    counts = {w: int(n) for w, n in rows("phrase.occ")}
    primary = dict(rows("heterophony1.list"))
    entries = {}

    def add(word, syllables):
        # Retain Taiwan's Big5 single-character repertoire; use the same
        # repertoire for multi-syllable entries. All fit in a 16-bit scalar.
        parsed = tuple(map(reading, syllables))
        if len(word) != len(parsed) or not 1 <= len(word) <= 8:
            return
        n = counts.get(word, 0)
        # The corpus frequently uses 台 where the lexicon also offers 臺.
        if "臺" in word:
            n = max(n, counts.get(word.replace("臺", "台"), 0) // 2)
        if len(word) == 1 and primary.get(word, syllables[0]) != syllables[0]:
            n //= 20
        entries[word, parsed] = n

    chars = set()
    for char, syllable, *info in rows("BPMFBase.txt"):
        if info[-1] == "big5" and len(char) == 1 and "\u4e00" <= char <= "\u9fff":
            chars.add(char)
            add(char, [syllable])
    for word, *syllables in rows("BPMFMappings.txt"):
        if all(c in chars for c in word):
            add(word, syllables)

    bases = sorted({s for _, seq in entries for s, _ in seq})
    ids = {s: i for i, s in enumerate(bases, 1)}
    assert 400 <= len(bases) < 512
    assert all(1 <= len(s) <= 3 and all("ㄅ" <= k <= "ㄩ" for k in s) for s in bases)
    by_first = {s: bytearray() for s in bases}
    for (word, seq), n in sorted(entries.items(), key=lambda e: -e[1]):
        # Sort by unrounded occurrence. Store a smaller log weight for the
        # runtime segmenter. A word record is two bytes plus four per syllable.
        weight = min(255, round(10 * math.log2(n + 1)))
        tagged = [ids[s] * 8 + tone for s, tone in seq]
        bucket = by_first[seq[0][0]]
        bucket.extend(pack(f"<BB{len(word)}H", len(word), weight, *tagged))
        bucket.extend(word.encode("utf-16-le"))
    binary = bytearray(b"DKIME01\n")
    binary.extend(pack("<H", len(bases)))
    for s, bucket in by_first.items():
        key = s.encode("utf-8")
        binary.extend(pack("<BI", len(key), len(bucket)))
        binary.extend(key)
        binary.extend(bucket)
    return binary, len(chars), len(bases), len(entries), len({w for w, _ in entries if len(w) > 1})


def main():
    notice = (
        "Discodle's Mandarin lexicon is derived from OpenVanilla McBopomofo.\n"
        "BPMFBase.txt, BPMFMappings.txt, phrase.occ and heterophony1.list have\n"
        "been filtered, re-ranked and encoded for the Kindle client.\n"
        f"https://github.com/openvanilla/McBopomofo/tree/{REV}/Source/Data\n\n"
        + source("LICENSE.txt")
    )
    binary, chars, bases, entries, phrases = generate()
    ASSETS.mkdir(exist_ok=True)
    (ASSETS / "mandarin-LICENSE.txt").write_bytes(notice.encode("utf-8"))
    (ASSETS / "mandarin.bin").write_bytes(binary)
    print(f"{chars} characters, {bases} syllables, {phrases} phrases, {entries} readings, {len(binary)} bytes")


if __name__ == "__main__":
    main()
