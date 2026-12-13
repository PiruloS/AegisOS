(function () {
  if (window.top !== window.self) return;

  var isYouTubeTV =
    location.hostname.indexOf("youtube.com") !== -1 &&
    location.pathname.indexOf("/tv") === 0;

  var hudTimer = null;
  // Language of the TV: the daemon starts the browser with --accept-lang=<tv lang>, so navigator.language follows it.
  var lang = ((navigator.language || "es") + "").toLowerCase().indexOf("en") === 0 ? "en" : "es";
  var T = {
    es: { SPACE: "Espacio", BACK: "Borrar", ENTER: "Enter", CLOSE: "Cerrar", SYM: "#+=", ACC: "áé", ABC: "abc", MAY: "MAY",
          osk: "Teclado OSK", nav: "Navegar", ok: "Abrir / Pausar", air: "Cursor Libre", home: "Volver a Aegis OS", dpad: "D-Pad", inicio: "Inicio" },
    en: { SPACE: "Space", BACK: "Delete", ENTER: "Enter", CLOSE: "Close", SYM: "#+=", ACC: "áé", ABC: "abc", MAY: "SHIFT",
          osk: "On-screen keyboard", nav: "Navigate", ok: "Open / Pause", air: "Free cursor", home: "Back to Aegis OS", dpad: "D-Pad", inicio: "Home" }
  }[lang];
  // Special keys are tokens starting with "@@" so a typed "@" is never confused with them.
  var oskLayers = {
    abc: [
      ["1", "2", "3", "4", "5", "6", "7", "8", "9", "0", "-", "_"],
      ["q", "w", "e", "r", "t", "y", "u", "i", "o", "p", "/"],
      ["a", "s", "d", "f", "g", "h", "j", "k", "l", "ñ", "@"],
      ["@@MAY", "z", "x", "c", "v", "b", "n", "m", ".", ":"],
      ["@@SYM", "@@ACC", ".com", "@@SPACE", "@@BACK", "@@ENTER", "@@CLOSE"]
    ],
    sym: [
      ["!", "#", "$", "%", "&", "*", "+", "=", "?", "(", ")", ","],
      [";", "'", "\"", "~", "^", "\\", "|", "<", ">", "[", "]"],
      ["{", "}", "`", "-", "_", "/", "@", ".", ":", "€"],
      ["@", "¿", "¡", "°", "·", "£", "¥", "§"],
      ["@@ABC", "@@ACC", ".com", "@@SPACE", "@@BACK", "@@ENTER", "@@CLOSE"]
    ],
    acc: [
      ["á", "é", "í", "ó", "ú", "ü", "ñ", "ç", "¿", "¡"],
      ["à", "è", "ì", "ò", "ù", "â", "ê", "î", "ô", "û"],
      ["ä", "ë", "ï", "ö", "ã", "õ", "å", "ø", "ß", "æ"],
      ["@@MAY", "œ", "ý", "ÿ", "š", "ž", "č", "ł"],
      ["@@ABC", "@@SYM", ".com", "@@SPACE", "@@BACK", "@@ENTER", "@@CLOSE"]
    ]
  };
  var oskLayer = "abc";
  var oskRows = function () { return oskLayers[oskLayer]; };
  var oskOpen = false;
  // 0 = lower case, 1 = upper case for the next key only, 2 = caps lock (press shift again).
  var oskCaps = 0;
  var oskR = 1;
  var oskC = 0;
  var oskTarget = null;

  function isEditable(el) {
    if (!el || el.id === "aegis-osk" || (el.closest && el.closest("#aegis-osk"))) return false;
    var tag = (el.tagName || "").toUpperCase();
    if (tag === "TEXTAREA") return !el.disabled && !el.readOnly;
    if (tag === "INPUT") {
      var tp = (el.type || "text").toLowerCase();
      return ["text", "search", "email", "password", "url", "tel", "number", ""].indexOf(tp) !== -1 && !el.disabled && !el.readOnly;
    }
    return !!el.isContentEditable;
  }

  function setNativeValue(el, val) {
    var proto = el.tagName === "TEXTAREA" ? window.HTMLTextAreaElement.prototype : window.HTMLInputElement.prototype;
    var desc = proto && Object.getOwnPropertyDescriptor(proto, "value");
    if (desc && typeof desc.set === "function") {
      desc.set.call(el, val);
    } else {
      el.value = val;
    }
    el.dispatchEvent(new Event("input", { bubbles: true }));
    el.dispatchEvent(new Event("change", { bubbles: true }));
  }

  function ensureOSK() {
    if (!document.body) return null;
    var box = document.getElementById("aegis-osk");
    if (!box) {
      box = document.createElement("div");
      box.id = "aegis-osk";
      document.body.appendChild(box);
    }
    return box;
  }

  function isLetter(s) {
    return s.length === 1 && s.toLowerCase() !== s.toUpperCase();
  }

  function keyLabel(raw) {
    if (raw.indexOf("@@") === 0) {
      var k = raw.slice(2);
      if (k === "MAY") return oskCaps === 2 ? T.MAY + " ▲▲" : (oskCaps === 1 ? T.MAY + " ▲" : T.MAY);
      return T[k];
    }
    return (oskCaps && isLetter(raw)) ? raw.toUpperCase() : raw;
  }

  function renderOSK() {
    var box = ensureOSK();
    if (!box) return;
    if (!oskOpen) {
      box.classList.remove("open");
      return;
    }
    box.classList.add("open");
    box.innerHTML = "";
    var rows = oskRows();
    for (var r = 0; r < rows.length; r++) {
      var rowDiv = document.createElement("div");
      rowDiv.className = "osk-row";
      for (var c = 0; c < rows[r].length; c++) {
        (function (rr, cc, raw) {
          var btn = document.createElement("button");
          btn.type = "button";
          btn.className = "osk-key" + (rr === oskR && cc === oskC ? " sel" : "") + (raw === "@@ENTER" ? " accept" : "");
          btn.textContent = keyLabel(raw);
          btn.addEventListener("mousedown", function (ev) { ev.preventDefault(); });
          btn.addEventListener("click", function (ev) {
            ev.preventDefault();
            ev.stopPropagation();
            oskR = rr; oskC = cc;
            pressOskKey(raw);
          });
          rowDiv.appendChild(btn);
        })(r, c, rows[r][c]);
      }
      box.appendChild(rowDiv);
    }
  }

  function setLayer(name) {
    oskLayer = name;
    oskR = Math.min(oskR, oskRows().length - 1);
    oskC = Math.min(oskC, oskRows()[oskR].length - 1);
    renderOSK();
  }

  function pressOskKey(raw) {
    if (raw === "@@CLOSE") {
      oskOpen = false;
      renderOSK();
      return;
    }
    if (raw === "@@MAY") {
      oskCaps = (oskCaps + 1) % 3;
      renderOSK();
      return;
    }
    if (raw === "@@SYM") { setLayer("sym"); return; }
    if (raw === "@@ACC") { setLayer("acc"); return; }
    if (raw === "@@ABC") { setLayer("abc"); return; }
    var tgt = isEditable(oskTarget) ? oskTarget : document.activeElement;
    if (!isEditable(tgt)) {
      tgt = document.querySelector("input:not([type=hidden]):not([disabled]), textarea:not([disabled])");
    }
    if (!tgt) return;
    oskTarget = tgt;
    // Upper case applies to this key only (state 1), or until shift is pressed again (state 2).
    var typed = raw;
    if (oskCaps && isLetter(raw)) {
      typed = raw.toUpperCase();
      if (oskCaps === 1) oskCaps = 0;
    }
    if (tgt.isContentEditable) {
      if (raw === "@@BACK") document.execCommand("delete");
      else if (raw === "@@SPACE") document.execCommand("insertText", false, " ");
      else if (raw !== "@@ENTER") document.execCommand("insertText", false, typed);
    } else {
      var cur = String(tgt.value || "");
      if (raw === "@@BACK") {
        // Array.from keeps a character outside the basic range (emoji) in one piece.
        var chars = Array.from(cur);
        chars.pop();
        setNativeValue(tgt, chars.join(""));
      } else if (raw === "@@SPACE") {
        setNativeValue(tgt, cur + " ");
      } else if (raw === "@@ENTER") {
        oskOpen = false;
        renderOSK();
        tgt.dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", code: "Enter", keyCode: 13, which: 13, bubbles: true }));
        tgt.dispatchEvent(new KeyboardEvent("keyup", { key: "Enter", code: "Enter", keyCode: 13, which: 13, bubbles: true }));
        if (tgt.form && typeof tgt.form.requestSubmit === "function") tgt.form.requestSubmit();
        else if (tgt.form && typeof tgt.form.submit === "function") tgt.form.submit();
        return;
      } else {
        setNativeValue(tgt, cur + typed);
      }
    }
    renderOSK();
  }

  function toggleOSK(force) {
    oskOpen = (typeof force === "boolean") ? force : !oskOpen;
    oskR = 1;
    oskC = 0;
    renderOSK();
  }

  document.addEventListener("focusin", function (e) {
    if (isEditable(e.target)) {
      oskTarget = e.target;
      toggleOSK(true);
    }
  }, true);

  function ensureHUD() {
    if (!document.body) return null;
    var el = document.getElementById("aegis-tv-hud");
    if (!el) {
      el = document.createElement("div");
      el.id = "aegis-tv-hud";
      el.innerHTML =
        '<span class="key">D-Pad</span>Navegar' +
        '<span class="sep">|</span>' +
        '<span class="key">OK</span>Abrir / Pausar' +
        '<span class="sep">|</span>' +
        '<span class="key">Air Mouse</span>Cursor Libre' +
        '<span class="sep">|</span>' +
        '<button type="button" class="aegis-osk-btn" id="aegis-hud-osk">Teclado OSK</button>' +
        '<span class="sep">|</span>' +
        '<span class="key">Inicio</span>Volver a Aegis OS';
      document.body.appendChild(el);
      var ob = document.getElementById("aegis-hud-osk");
      if (ob) {
        ob.addEventListener("mousedown", function (ev) { ev.preventDefault(); });
        ob.addEventListener("click", function (ev) { ev.preventDefault(); toggleOSK(); });
      }
    }
    return el;
  }

  function showHUD(persistMenu) {
    var el = ensureHUD();
    if (!el) return;
    el.classList.add("visible");
    if (hudTimer) clearTimeout(hudTimer);
    if (!persistMenu) {
      hudTimer = setTimeout(function () {
        el.classList.remove("visible");
      }, 4000);
    }
  }

  function refreshMenuVisibility() {
    var v = document.querySelector("video");
    var playing = v && !v.paused && v.currentTime > 0 && v.videoWidth > 0;
    showHUD(!playing);
  }

  if (document.readyState === "loading") {
    document.addEventListener("DOMContentLoaded", refreshMenuVisibility);
  } else {
    refreshMenuVisibility();
  }
  setInterval(refreshMenuVisibility, 2500);

  window.addEventListener(
    "keydown",
    function (e) {
      // Lock Web App inside kiosk/app window: block browser-escape shortcuts
      if (
        e.key === "F11" ||
        ((e.ctrlKey || e.metaKey) &&
          ["t", "n", "w", "l", "h", "j", "r", "q"].indexOf((e.key || "").toLowerCase()) !== -1) ||
        (e.altKey && (e.key === "ArrowLeft" || e.key === "ArrowRight" || e.key === "F4"))
      ) {
        e.preventDefault();
        e.stopPropagation();
        return;
      }
      if (e.key === "F2") {
        toggleOSK();
        e.preventDefault();
        return;
      }
      if (oskOpen) {
        if (e.key === "Escape") {
          toggleOSK(false);
          e.preventDefault();
          return;
        }
        if (e.key === "ArrowUp") { oskR = (oskR + oskRows().length - 1) % oskRows().length; oskC = Math.min(oskC, oskRows()[oskR].length - 1); renderOSK(); e.preventDefault(); return; }
        if (e.key === "ArrowDown") { oskR = (oskR + 1) % oskRows().length; oskC = Math.min(oskC, oskRows()[oskR].length - 1); renderOSK(); e.preventDefault(); return; }
        if (e.key === "ArrowLeft") { oskC = (oskC + oskRows()[oskR].length - 1) % oskRows()[oskR].length; renderOSK(); e.preventDefault(); return; }
        if (e.key === "ArrowRight") { oskC = (oskC + 1) % oskRows()[oskR].length; renderOSK(); e.preventDefault(); return; }
        if (e.key === "Enter") { pressOskKey(oskRows()[oskR][oskC]); e.preventDefault(); return; }
      }
      if (e.key === "F1" || e.key === "ContextMenu" || e.key === "m") {
        showHUD(false);
      }
      if (isYouTubeTV) return;

      if (e.key === "MediaPlayPause") {
        var v = document.querySelector("video");
        if (v) {
          if (v.paused) v.play();
          else v.pause();
          e.preventDefault();
        }
      } else if (e.key === "PageDown" && !playerOnScreen()) {
        scrollPages(0.7);
        e.preventDefault();
      } else if (e.key === "PageUp" && !playerOnScreen()) {
        scrollPages(-0.7);
        e.preventDefault();
      } else if ((e.key === "Home" || e.key === "End") && !isEditable(document.activeElement) && !playerOnScreen()) {
        scrollEdge(e.key === "End");
        e.preventDefault();
      } else if (e.key === "ArrowDown" || e.key === "ArrowUp") {
        setTimeout(function () {
          var ae = document.activeElement;
          if (ae && ae !== document.body && typeof ae.scrollIntoView === "function") {
            ae.scrollIntoView({ block: "nearest", inline: "nearest", behavior: "smooth" });
          }
        }, 30);
      }
    },
    true
  );

  // Review 0.9.0 M-5/M-6: a player owns Home/End/Page keys and the pad. True when anything is full screen
  // (a video, a div of YouTube, a canvas game) or a <video> covers a good part of the window.
  function playerOnScreen() {
    if (document.fullscreenElement) return true;
    var vs = document.getElementsByTagName("video");
    var vw = window.innerWidth || 1, vh = window.innerHeight || 1;
    for (var i = 0; i < vs.length; i++) {
      var r = vs[i].getBoundingClientRect();
      var w = Math.min(r.right, vw) - Math.max(r.left, 0);
      var h = Math.min(r.bottom, vh) - Math.max(r.top, 0);
      if (w > 0 && h > 0 && w * h >= 0.25 * vw * vh) return true;
    }
    return false;
  }

  // ---- R4: scrolling helpers (keyboard Page Up/Down, Home/End and the gamepad share them) ----
  function isScrollable(el) {
    if (!el || el === document.body || el === document.documentElement) return false;
    var cs = getComputedStyle(el);
    var oy = cs.overflowY;
    return (oy === "auto" || oy === "scroll" || oy === "overlay") && el.scrollHeight > el.clientHeight + 4;
  }

  // The element that scrolls under the middle of the screen (single-page apps such as Stremio scroll an inner box).
  function scrollTarget() {
    var el = document.elementFromPoint(Math.round(window.innerWidth / 2), Math.round(window.innerHeight / 2));
    while (el && el !== document.body && el !== document.documentElement) {
      if (isScrollable(el)) return el;
      el = el.parentElement;
    }
    return document.scrollingElement || document.documentElement;
  }

  function viewH(t) {
    return (t === document.scrollingElement || t === document.documentElement) ? window.innerHeight : t.clientHeight;
  }

  function scrollByY(dy, smooth) {
    var t = scrollTarget();
    t.scrollBy({ top: dy, behavior: smooth ? "smooth" : "auto" });
  }

  // pages: 1 = one page down, -1 = one page up; 3 = jump of three pages.
  function scrollPages(pages) {
    var t = scrollTarget();
    scrollByY(Math.round(viewH(t) * 0.85 * pages), true);
  }

  function scrollEdge(toEnd) {
    var t = scrollTarget();
    t.scrollTo({ top: toEnd ? t.scrollHeight : 0, behavior: "smooth" });
  }

  // ---- R4: Ctrl+V / Shift+Insert fallback ----
  // Chromium pastes by itself when the X clipboard has an owner. When the key does nothing (no paste event), read the
  // clipboard through the page API (allowed by the ClipboardAllowedForUrls policy) and insert it.
  var pasteSeen = false;
  document.addEventListener("paste", function () { pasteSeen = true; }, true);

  function insertPasted(text) {
    var tgt = document.activeElement;
    if (!isEditable(tgt) || !text) return;
    if (tgt.isContentEditable) { document.execCommand("insertText", false, text); return; }
    if (document.execCommand("insertText", false, text)) return;
    var s = tgt.selectionStart, e2 = tgt.selectionEnd, cur = String(tgt.value || "");
    if (typeof s === "number") {
      setNativeValue(tgt, cur.slice(0, s) + text + cur.slice(e2));
      try { tgt.setSelectionRange(s + text.length, s + text.length); } catch (err) {}
    } else {
      setNativeValue(tgt, cur + text);
    }
  }

  function pasteFromClipboard() {
    if (!navigator.clipboard || typeof navigator.clipboard.readText !== "function") return;
    navigator.clipboard.readText().then(insertPasted, function () {});
  }

  window.addEventListener("keydown", function (e) {
    var k = (e.key || "").toLowerCase();
    var isPaste = ((e.ctrlKey || e.metaKey) && !e.altKey && k === "v") || (e.shiftKey && e.key === "Insert");
    if (!isPaste || !isEditable(document.activeElement)) return;
    pasteSeen = false;
    setTimeout(function () { if (!pasteSeen) pasteFromClipboard(); }, 150);
  }, true);

  // ---- R4: gamepad scrolling (Gamepad API; Chromium reads it with no extra package) ----
  // Right stick: smooth scroll (up/down and sideways). RT / LT: one page down / up. RB / LB: jump three pages.
  // R3 (press the right stick): go to the end. L3: go to the top. The d-pad and A / B are left to the page.
  var padHeld = {};
  var padLast = 0;

  function padPressed(gp, i) {
    var b = gp.buttons[i];
    return !!b && (b.pressed || b.value > 0.6);
  }

  function padEdge(gp, i, fn) {
    var key = gp.index + ":" + i;
    var down = padPressed(gp, i);
    if (down && !padHeld[key]) fn();
    padHeld[key] = down;
  }

  function padCurve(v) {
    var dead = 0.18;
    var a = Math.abs(v);
    if (a < dead) return 0;
    a = (a - dead) / (1 - dead);
    return (v < 0 ? -1 : 1) * a * a;
  }

  function padTick(now) {
    requestAnimationFrame(padTick);
    var dt = padLast ? Math.min(now - padLast, 100) : 16;
    padLast = now;
    if (!navigator.getGamepads) return;
    var pads = navigator.getGamepads();
    if (playerOnScreen()) return;  // M-5 / R5 B-5: any full screen element or a big visible <video>
    for (var n = 0; n < pads.length; n++) {
      var gp = pads[n];
      if (!gp || !gp.connected) continue;
      var std = gp.mapping === "standard";
      if (!std && gp.axes.length < 4) continue;
      // Standard mapping: axes 2 and 3 are the right stick. Pads without a mapping rarely expose the buttons below.
      var sx = padCurve(gp.axes[2] || 0);
      var sy = padCurve(gp.axes[3] || 0);
      if (sx || sy) {
        var t = scrollTarget();
        var speed = 1800 * dt / 1000; // pixels per second at full tilt
        t.scrollBy({ top: Math.round(sy * speed), left: Math.round(sx * speed), behavior: "auto" });
      }
      if (!std) continue;
      padEdge(gp, 7, function () { scrollPages(1); });
      padEdge(gp, 6, function () { scrollPages(-1); });
      padEdge(gp, 5, function () { scrollPages(3); });
      padEdge(gp, 4, function () { scrollPages(-3); });
      padEdge(gp, 11, function () { scrollEdge(true); });
      padEdge(gp, 10, function () { scrollEdge(false); });
    }
  }
  requestAnimationFrame(padTick);
})();
