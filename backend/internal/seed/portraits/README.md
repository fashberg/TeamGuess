# Demo portraits

Portraits for the default demo data (fictional colleagues of the company demo, adults of the Brandt demo family),
embedded into the API binary (`go:embed` in `../portraits.go`).

- **Origin:** AI-generated with the OpenAI Images API, model `gpt-image-2` (quality "low", 1024×1024), on
  2026-12-03; downscaled to 320×320 JPEG (quality 82, no metadata).
- **No real persons:** every prompt describes an ordinary fictional adult (approximate age, background, hair,
  clothing – see `manifest.json`) and explicitly excludes celebrities and real people. The images depict no real,
  identifiable person.
- **License:** released under [CC0 1.0](https://creativecommons.org/publicdomain/zero/1.0/) (public domain
  dedication); you may alternatively use them under the license of this project.

`manifest.json` lists every file with its gender (`f`/`m`), the approximate apparent age used in the prompt, the age
bucket and the full prompt. The seed picks each portrait at most once per tenant and prefers faces whose age fits
the person (older faces for grandparents, sepia-toned for the deceased generation). Children and pets never get a
photo (placeholders instead).
