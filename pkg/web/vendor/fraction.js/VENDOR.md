# Vendored fraction.js

Exact fractions for the page's amounts and exchange rates, from the npm package
**`fraction.js` 5.3.4** (https://www.npmjs.com/package/fraction.js, upstream
https://github.com/rawify/Fraction.js). License: **MIT**, see `LICENSE`. It has
no dependencies of its own.

- Tarball: https://registry.npmjs.org/fraction.js/-/fraction.js-5.3.4.tgz
- npm integrity: `sha512-1X1NTtiJphryn/uLQz3whtY6jK3fTqoE3ohKs0tT+Ujr1W59oopxmoEh7Lu5p6vBaPbgoM0bzveAW4Qi5RyWDQ==`

| File | Origin |
|------|--------|
| `fraction.mjs` | upstream `dist/fraction.mjs`, unmodified |
| `fraction.d.mts` | upstream types, unmodified |
| `LICENSE` | upstream, unmodified |

It is kept here, rather than installed by npm, so that building the page needs
no Node: `make web` bundles it into `app.js`. Only `src/lib/decimal.ts` imports
it.

To upgrade, download the new tarball, check it against its npm integrity value,
replace the upstream files above, and update the version and the integrity
value in this file.
