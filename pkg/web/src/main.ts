// Entry point of the web page: `make web` bundles this file and everything it
// imports into static/app.js. One bundle, so the content hash the server adds
// to its URL (pkg/api/static_version.go) covers every module.
//
// The order matters: each module sets up its part of the page when it loads.
import "./router";
import "./calc";
import "./combobox";
import "./multiselect";
import "./datefield";
import "./transactions";
import "./balances";
import "./categories";
import "./settings";
import "./reports";
