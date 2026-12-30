# Third-party software shipped with OpenNeko

The source code in this repository is distributed under the
[Apache License 2.0](LICENSE) unless a file clearly states different terms.
This file lists third-party software that ships with OpenNeko, and the
additional license obligations it carries.

This file complements [NOTICE](NOTICE). Operators who redistribute OpenNeko in
any form should ship LICENSE, NOTICE, this file, and any applicable third-party
license texts alongside their distribution.

---

## Bundled skills

Every bundled skill and every skill in a bundled solution pack is Apache-2.0.

| Component | License | Notes |
|---|---|---|
| `skill-creator` skill | Apache-2.0 | Authored by Anthropic. Keep its `LICENSE.txt` and attribution. |

---

## Sandbox skill packages

The sandbox recipe image installs these npm packages from
`recipes/sandbox/skills/package-lock.json`. The bundled `xlsx`, `docx`,
`pptx` and `pdf` skills use them. The OpenNeko images do not carry them.

| Package | Version | License | Notes |
|---|---|---|---|
| `fflate` | 0.8.3 | MIT | Reads and writes the zip container of a workbook, document or deck |
| `fast-xml-parser` | 5.12.0 | MIT | Reads and writes workbook, document and deck XML |
| `fast-xml-builder`, `strnum`, `anynum`, `path-expression-matcher`, `xml-naming`, `is-unsafe`, `@nodable/entities` | as locked | MIT | Dependencies of `fast-xml-parser` |
| `fast-formula-parser` | 1.0.19 | MIT | Calculates formulas; holds a copy of SheetJS SSF (Apache-2.0) to format numbers |
| `chevrotain`, `regexp-to-ast` | 7.1.2, 0.5.0 | Apache-2.0, MIT | Parser toolkit of `fast-formula-parser` |
| `bahttext` | 1.1.0 | MIT | Dependency of `fast-formula-parser` |
| `@formulajs/formulajs` | 4.6.1 | MIT | Calculates the functions that `fast-formula-parser` lacks |
| `bessel` | 1.0.2 | Apache-2.0 | Engineering functions for both formula packages |
| `jstat` | 1.9.6 | MIT | Statistics functions for both formula packages |
| `pdf-lib` | 1.17.1 | MIT | Creates and changes PDF files, pages and forms |
| `@pdf-lib/fontkit` | 1.1.1 | MIT | Embeds TrueType and OpenType fonts in a PDF |
| `@pdf-lib/standard-fonts`, `@pdf-lib/upng` | 1.0.0, 1.0.1 | MIT | Dependencies of `pdf-lib` |
| `pako` | 1.0.11 | MIT AND Zlib | Compresses PDF streams for `pdf-lib`; holds a port of zlib under the Zlib license |
| `tslib` | 1.14.1 | 0BSD | Runtime helpers of `pdf-lib` |
| `pdfjs-dist` | 6.5.438 | Apache-2.0 | Reads PDF text, form fields and bookmarks. It carries Adobe CMap files (BSD-3-Clause), which the skill uses to read CJK text, and Foxit and Liberation fonts (BSD-style and SIL OFL 1.1), which the skill does not use |
| `@napi-rs/canvas` | 1.1.0 | MIT | Optional package of `pdfjs-dist`. The CI test run installs it; the sandbox image leaves it out |

The sandbox recipe image also installs two Debian font packages. The `pdf`
skill embeds a subset of them in a PDF when its built-in fonts cannot draw a
character. The image keeps only the faces in the table.

| Package | Version | License | Faces kept |
|---|---|---|---|
| `fonts-dejavu-core` | 2.37-6 | Bitstream Vera license; DejaVu changes are public domain | DejaVu Sans, DejaVu Sans Bold, DejaVu Sans Mono. They draw ₹, arrows, Greek and Cyrillic |
| `fonts-droid-fallback` | 6.0.1r16-1.1 | Apache-2.0 | Droid Sans Fallback. It draws Chinese, Japanese and Korean |

---

## Other notable dependencies

OpenNeko's runtime dependencies are listed in the `package.json` and `go.mod` files across the monorepo. The substantial ones with non-Apache-2.0 licenses:

| Package | License | Notes |
|---|---|---|
| `react-router` (with `cookie`, `set-cookie-parser`) | MIT | Client router of the static web app build |
| `zod` | MIT | Schema validation |
| TinyASR (engine) | Apache-2.0 | Turns speech into text in the browser; shipped with the web app under `voice/`, with its LICENSE. The browser downloads the voice packs from https://huggingface.co/TelegramMessenger/TinyASR. Source: https://github.com/dkaraush/tinyasr |
| Silero VAD | MIT | Finds the speech in a recording; shipped with TinyASR. Copyright 2020-present Silero Team. Source: https://github.com/snakers4/silero-vad |
| DuckDB CLI | MIT | Shipped in the `neko-serve` image; runs SQL over sheet tables |
| `github.com/xuri/excelize/v2` | BSD-3-Clause | Reads Excel files in `openneko serve` |
| `github.com/vektah/gqlparser/v2` | MIT | Parses the saved queries of a pack in `openneko web` |
| `github.com/ledongthuc/pdf` | BSD-3-Clause | Reads PDF text in `openneko serve` |
| `github.com/parquet-go/parquet-go` | Apache-2.0 | Writes sheet tables as Parquet |
| `github.com/aws/aws-sdk-go-v2` (`config`, `credentials`, `service/s3`) | Apache-2.0 | Reads and writes the files bucket in `openneko serve` when `OPENNEKO_FILES_BUCKET` is set; DeepORG already links it |
| `github.com/cenkalti/backoff/v5` | MIT | Retries in the OTLP trace exporter of `openneko serve` |
| `github.com/grpc-ecosystem/grpc-gateway/v2` | BSD-3-Clause | Linked by the OTLP trace exporter of `openneko serve` |
| `github.com/go-sql-driver/mysql` | MPL-2.0 | MySQL and MariaDB client of the source check and the Magento pack in `openneko web`; DeepORG already links it. MPL-2.0 covers its own files only; OpenNeko ships them unchanged |
| `github.com/riverqueue/river` (with `riverdriver`, `riverpgxv5`, `rivershared`, `rivertype`) | MPL-2.0 | Job queue of `openneko web`, in the `river` schema. MPL-2.0 covers River's own files only; OpenNeko ships them unchanged. Source: https://github.com/riverqueue/river |
| `github.com/tidwall/gjson`, `sjson`, `match`, `pretty` | MIT | Linked by River |
| `golang.org/x/sys` (`windows`) | BSD-3-Clause | Sets access lists, job objects, file locks and stop events in the Windows build of `openneko`; DeepORG already links it |
| `golang.org/x/text` | BSD-3-Clause | Sorts skill names in `openneko web`; DeepORG already links it |
| `github.com/go-webauthn/webauthn` v0.18.2, `github.com/go-webauthn/x` | BSD-3-Clause | Checks passkey registration and approval in `openneko web` |
| `github.com/fxamacker/cbor/v2`, `github.com/x448/float16` | MIT | Reads the CBOR of a passkey; linked by `go-webauthn` |
| `github.com/tinylib/msgp`, `github.com/philhofer/fwd` | MIT | Linked by `go-webauthn` |
| `golang.org/x/net` (`idna`, `publicsuffix`) | BSD-3-Clause | Converts the host of an OpenAPI import URL to ASCII in `openneko web`; refuses an egress wildcard on a public suffix in `openneko web` and in the sandbox image; DeepORG already links it |

Run `pnpm licenses ls -P` from the repo root to see the full transitive list at a given snapshot.

---

## Reporting

Discrepancies, missing attributions, or compliance questions: https://github.com/open-neko/openneko/issues.
