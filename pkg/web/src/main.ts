// Entry point of the web page: `make web` bundles this file and everything it
// imports into static/app.js. One bundle, so the content hash the server adds
// to its URL (pkg/api/static_version.go) covers every module.
//
// lib/ has what the pages share, widgets/ the enhanced form fields and menus,
// pages/ one module or folder per page.
//
// The order matters: each module sets up its part of the page when it loads.
import "./pages/auth";
import "./widgets/sign-toggle"; // before the calculator, which wraps its row
import "./widgets/calculator";
import "./widgets/date-field";
import "./pages/transactions/list";
import "./pages/transactions/form";
import "./pages/balances/form"; // before detail: /balances/new is not a balance's uid
import "./pages/balances/list";
import "./pages/balances/detail";
import "./pages/categories";
import "./pages/settings";
import "./pages/reports";
