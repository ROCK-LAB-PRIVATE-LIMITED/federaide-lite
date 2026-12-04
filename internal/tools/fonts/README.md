Standard Symbols PS 2.00 is copyright 2015 by URW Software. The unmodified
Type 1 font is from the URW Base 35 collection and is distributed under the
GNU Affero General Public License version 3, found in the repository root.
The [upstream font license](https://github.com/ArtifexSoftware/urw-base35-fonts/blob/master/LICENSE)
also grants an exception for embedding its font programs in PostScript and
PDF documents that use them to display or print text.

Noto Sans Bengali 3.011 and Noto Sans Devanagari 2.007 are unmodified
TrueType fonts from the Noto project. They are redistributed under the
[SIL Open Font License](NotoSans-OFL.txt).

The PDF tools look for fallback fonts by Unicode glyph coverage. Place TTF,
OTF, TTC, or OTC files in the workspace's `fonts/` directory. On desktop
the tools also look in the system and user font directories. For a PDF that
already exists, the reader checks for a `fonts/` directory beside the PDF.
The iPhone worker supports the same file formats and keeps a smaller font
memory budget.

When local fonts lack a glyph, the PDF tool can fetch a Noto WOFF1 subset
from Fontsource and cache the decoded font under `~/.fedlite/fonts/`.
It requests only font families and subset files. Embedded fonts and cached
subsets can be used offline. The Bengali, Devanagari, and Standard Symbols
fonts are still embedded in the executable.

The `renderpdf` tool accepts an optional list of language names or tags,
such as `"languages": ["Traditional Chinese", "English"]` or
`"languages": ["zh-Hant", "en"]`. The tool selects fonts automatically.
With no language hint, kana and Hangul supply Japanese and Korean hints.
Han text without a regional hint defaults to Simplified Chinese.
