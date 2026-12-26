# Taiwanese Zhuyin · 大千注音

Tap **注音** in a message, search or supported text field. The four staggered rows mirror the [Taiwan Standard layout](https://github.com/openvanilla/McBopomofo/blob/154a5537b6e22cafc057d2f3b00674662d261b5c/Source/Engine/Mandarin/Mandarin.cpp#L710-L756). The small labels correspond to physical keyboard keys.

| Physical row | Zhuyin row |
| --- | --- |
| `1234567890-` | ㄅ ㄉ ˇ ˋ ㄓ ˊ ˙ ㄚ ㄞ ㄢ ㄦ |
| `QWERTYUIOP` | ㄆ ㄊ ㄍ ㄐ ㄔ ㄗ ㄧ ㄛ ㄟ ㄣ |
| `ASDFGHJKL;` | ㄇ ㄋ ㄎ ㄑ ㄕ ㄘ ㄨ ㄜ ㄠ ㄤ |
| `ZXCVBNM,./` | ㄈ ㄌ ㄏ ㄒ ㄖ ㄙ ㄩ ㄝ ㄡ ㄥ |

Use the dedicated **ˉ** key below the rows for first tone. The other tones are **ˊ** (second), **ˇ** (third), **ˋ** (fourth), and **˙** (neutral). Enter the tone *after* each syllable. Tapping another tone replaces it. Backspace first erases the tone, then the phonetic symbols, then committed text.

- **你好:** tap `ㄋ ㄧ ˇ ㄏ ㄠ ˇ` (`S U 3 C L 3`), then choose **你好**. The draft stays unchanged until you commit a candidate.
- **臺灣:** enter `ㄊ ㄞ ˊ ㄨ ㄢ ˉ`. Both **台灣** and **臺灣** are available.
- **聯想詞:** after committing **明**, tap **天** for **明天**. After **好久**, tap **不見** for **好久不見**. Suggested endings append only the missing characters.
- Use the arrows to page through candidates. Space or Enter during composition selects the first highlighted candidate on the **current** page. For punctuation tap **符**.

Tone-free entry works when the next key clearly begins another syllable. To resolve ambiguity, enter a tone: `ㄒㄧㄢ` is one syllable, `ㄒㄧˉㄢˉ` is two. Enter at most eight syllables before choosing a candidate.

## Implementation and sources

Discodle uses its own offline Go composition engine backed by the [MIT-licensed McBopomofo dictionary](https://github.com/openvanilla/McBopomofo/tree/154a5537b6e22cafc057d2f3b00674662d261b5c/Source/Data), not the macOS application or a network prediction service. `assets/mandarin.bin` contains 13,102 distinct Hanzi and 141,559 distinct multi-character phrases, with 161,544 reading records covering 410 base syllables. Keep `assets/mandarin-LICENSE.txt` with the binary.

The first switch to **注音** opens and validates the 2,008,726-byte dictionary. Reading Chinese and typing on other keyboards do not require it. If it cannot be opened, the editor keeps the current keyboard and draft. The packed dictionary stays available across edits until a [sustained hide](idle.md) with another keyboard active; a Zhuyin editor keeps its phonetics, candidate page and dictionary.

Reading records are grouped by first syllable and sorted by occurrence. Single-character alternative readings are downweighted, and the compiler gives 臺 spellings credit for occurrences of the corresponding 台 forms. Explicit tones filter readings. Exact phrase matches come first; for longer sequences, a bounded search combines dictionary segments, retaining up to 12 alternatives at each boundary. A reverse index lets the engine predict endings using the last one to three committed Hanzi. Suggestions stop at punctuation.

This is dictionary-based prediction, not a personalized language model. It does not learn from private messages. Names, slang and characters beyond the retained Taiwan Big5 repertoire may be missing. Select shorter segments or individual characters if the intended phrase is absent.

To regenerate the asset with Python 3.10+, run `python tools/build_ime.py` from the project root. The generator downloads pinned `BPMFBase.txt`, `BPMFMappings.txt`, `phrase.occ`, `heterophony1.list` and license text, verifies their SHA-256 digests and writes the binary and notice. Normal builds and on-device input require no downloads. Run `go test ./internal/ime` for layout, phonetic conversion, segmentation, correction, prediction and malformed-dictionary tests.
