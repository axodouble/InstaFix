(function (global) {
  "use strict";

  var INSTAGRAM_HOST = /(^|\.)(instagram\.com|instagr\.am|ddinstagram\.com)$/i;
  var POST_PATH = /^\/(?:p|reel|reels|tv|share|stories)\/[^/]/i;
  var USER_POST_PATH = /^\/[^/]+\/(?:p|reel)\/[^/]/i;
  var REEL_PATH = /^\/(?:[^/]+\/)?(?:reel|reels|tv)\/([^/]+)\/?$/i;

  // Turn an Instagram post URL into the same path on the current InstaFix
  // origin. Already-fixed links are normalised to this origin too, so a
  // self-hosted page never sends people somewhere else by accident.
  function fixUrl(value, origin) {
    var raw = String(value || "").trim();
    if (!raw) return "";
    if (!/^[a-z][a-z0-9+.-]*:\/\//i.test(raw)) raw = "https://" + raw;

    var parsed;
    try { parsed = new URL(raw); } catch (e) { return ""; }
    if (parsed.protocol !== "http:" && parsed.protocol !== "https:") return "";

    var self = "";
    try { self = new URL(origin).hostname.toLowerCase(); } catch (e) {}

    var host = parsed.hostname.toLowerCase();
    var known = INSTAGRAM_HOST.test(host) || (self && host === self);
    if (!known) return "";

    if (!POST_PATH.test(parsed.pathname) && !USER_POST_PATH.test(parsed.pathname)) {
      return "";
    }

    return String(origin).replace(/\/+$/, "") + parsed.pathname + parsed.search + parsed.hash;
  }

  function reelID(pathname) {
    var match = String(pathname || "").match(REEL_PATH);
    return match ? match[1] : "";
  }

  if (typeof module !== "undefined" && module.exports) {
    module.exports = { fixUrl: fixUrl, reelID: reelID };
  }
  global.InstaFix = { fixUrl: fixUrl, reelID: reelID };

  if (typeof document === "undefined") return;

  // Theme cycle: system -> light -> dark -> system.
  var root = document.documentElement;
  var toggle = document.querySelector(".theme-toggle");
  if (toggle) {
    var order = ["system", "light", "dark"];

    function current() {
      var value = root.dataset.theme;
      return order.indexOf(value) === -1 ? "system" : value;
    }

    function apply(state) {
      root.dataset.theme = state;
      if (state === "light" || state === "dark") {
        root.style.colorScheme = state;
        try { localStorage.setItem("theme", state); } catch (e) {}
      } else {
        root.style.colorScheme = "";
        try { localStorage.removeItem("theme"); } catch (e) {}
      }
      var label = "Theme: " + state;
      toggle.setAttribute("aria-label", label);
      toggle.setAttribute("title", label);
    }

    apply(current());
    toggle.addEventListener("click", function () {
      apply(order[(order.indexOf(current()) + 1) % order.length]);
    });
  }

  // URL fixer.
  var form = document.getElementById("urlform");
  if (!form) return;

  var input = document.getElementById("urlin");
  var error = document.getElementById("fixer-error");
  var output = document.getElementById("fixer-output");
  var link = document.getElementById("result-link");
  var copy = document.getElementById("copybtn");
  var download = document.getElementById("downloadbtn");
  var copyStatus = document.getElementById("copy-status");
  var fixed = "";

  function setError(message) {
    error.textContent = message ? "↳ " + message : "";
    error.hidden = !message;
    input.setAttribute("aria-invalid", message ? "true" : "false");
  }

  function copyText(text) {
    if (navigator.clipboard && window.isSecureContext) {
      return navigator.clipboard.writeText(text);
    }
    return new Promise(function (resolve, reject) {
      var area = document.createElement("textarea");
      area.value = text;
      area.setAttribute("readonly", "");
      area.style.position = "fixed";
      area.style.opacity = "0";
      document.body.appendChild(area);
      area.select();
      var ok = false;
      try { ok = document.execCommand("copy"); } catch (e) {}
      area.remove();
      if (ok) resolve();
      else reject(new Error("copy failed"));
    });
  }

  input.addEventListener("input", function () {
    setError("");
    output.hidden = true;
    fixed = "";
  });

  form.addEventListener("submit", function (event) {
    event.preventDefault();
    fixed = fixUrl(input.value, window.location.origin);
    if (!fixed) {
      output.hidden = true;
      setError("That doesn't look like an Instagram post, reel, or story link.");
      input.focus();
      return;
    }
    setError("");
    link.href = fixed;
    link.textContent = fixed;

    var id = reelID(new URL(fixed).pathname);
    if (download) {
      download.hidden = !id;
      if (id) download.href = "/download/" + encodeURIComponent(id);
      else download.removeAttribute("href");
    }

    output.hidden = false;
    copy.textContent = "Copy";
    if (copyStatus) copyStatus.textContent = "";
    link.focus();
  });

  copy.addEventListener("click", function () {
    if (!fixed) return;
    copyText(fixed).then(function () {
      copy.textContent = "Copied";
      if (copyStatus) copyStatus.textContent = "Fixed link copied to clipboard.";
      window.setTimeout(function () { copy.textContent = "Copy"; }, 1600);
    }).catch(function () {
      copy.textContent = "Copy failed";
      if (copyStatus) copyStatus.textContent = "Could not copy. Select the link and copy it manually.";
    });
  });
})(typeof globalThis !== "undefined" ? globalThis : this);
