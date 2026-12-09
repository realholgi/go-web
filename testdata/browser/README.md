# PWA browser verification

The Ubuntu CI job runs the Chromium checks.

To run the checks locally, install Go, Node.js 22+ and Chromium or Chrome.
From the repository root, run:

```sh
CHROME='/path/to/chrome' node testdata/browser/check.mjs
```

The script builds the fixture from this module. It starts a headless browser
with a fresh profile. It tests loopback HTTP and an HTTPS reverse proxy. The
fixture's CSP uses exact hashes for its inline code.

The script checks that Chromium:

- Parses the root and mounted manifests without errors.
- Decodes each icon at its declared size.
- Finds no manifest on the page without PWA support.
