(function () {
  if (window.top !== window.self) return;

  var isYouTubeTV =
    location.hostname.indexOf("youtube.com") !== -1 &&
    location.pathname.indexOf("/tv") === 0;

  var hudTimer = null;
  var oskRows = [
    ["1", "2", "3", "4", "5", "6", "7", "8", "9", "0", "-", "_"],
    ["q", "w", "e", "r", "t", "y", "u", "i", "o", "p", "/"],
    ["a", "s", "d", "f", "g", "h", "j", "k", "l", "@"],
    ["MAY", "z", "x", "c", "v", "b", "n", "m", ".", ":"],
    [".com", "Espacio", "Borrar", "Enter", "Cerrar"]
  ];
  var oskOpen = false;
  var oskCaps = false;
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

  function renderOSK() {
    var box = ensureOSK();
    if (!box) return;
    if (!oskOpen) {
      box.classList.remove("open");
      return;
    }
    box.classList.add("open");
    box.innerHTML = "";
    for (var r = 0; r < oskRows.length; r++) {
      var rowDiv = document.createElement("div");
      rowDiv.className = "osk-row";
      for (var c = 0; c < oskRows[r].length; c++) {
        (function (rr, cc, raw) {
          var btn = document.createElement("button");
          btn.type = "button";
          btn.className = "osk-key" + (rr === oskR && cc === oskC ? " sel" : "") + (raw === "Enter" ? " accept" : "");
          var lbl = raw;
          if (oskCaps && lbl.length === 1 && lbl >= "a" && lbl <= "z") lbl = lbl.toUpperCase();
          else if (lbl === "MAY" && oskCaps) lbl = "MAY*";
          btn.textContent = lbl;
          btn.addEventListener("mousedown", function (ev) { ev.preventDefault(); });
          btn.addEventListener("click", function (ev) {
            ev.preventDefault();
            ev.stopPropagation();
            oskR = rr; oskC = cc;
            pressOskKey(raw);
          });
          rowDiv.appendChild(btn);
        })(r, c, oskRows[r][c]);
      }
      box.appendChild(rowDiv);
    }
  }

  function pressOskKey(raw) {
    if (raw === "Cerrar") {
      oskOpen = false;
      renderOSK();
      return;
    }
    if (raw === "MAY") {
      oskCaps = !oskCaps;
      renderOSK();
      return;
    }
    var tgt = isEditable(oskTarget) ? oskTarget : document.activeElement;
    if (!isEditable(tgt)) {
      tgt = document.querySelector("input:not([type=hidden]):not([disabled]), textarea:not([disabled])");
    }
    if (!tgt) return;
    oskTarget = tgt;
    if (tgt.isContentEditable) {
      if (raw === "Borrar") document.execCommand("delete");
      else if (raw === "Espacio") document.execCommand("insertText", false, " ");
      else if (raw !== "Enter") {
        var ins0 = (oskCaps && raw.length === 1) ? raw.toUpperCase() : raw;
        document.execCommand("insertText", false, ins0);
      }
    } else {
      var cur = String(tgt.value || "");
      if (raw === "Borrar") {
        setNativeValue(tgt, cur.slice(0, Math.max(0, cur.length - 1)));
      } else if (raw === "Espacio") {
        setNativeValue(tgt, cur + " ");
      } else if (raw === "Enter") {
        oskOpen = false;
        renderOSK();
        tgt.dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", code: "Enter", keyCode: 13, which: 13, bubbles: true }));
        tgt.dispatchEvent(new KeyboardEvent("keyup", { key: "Enter", code: "Enter", keyCode: 13, which: 13, bubbles: true }));
        if (tgt.form && typeof tgt.form.requestSubmit === "function") tgt.form.requestSubmit();
        else if (tgt.form && typeof tgt.form.submit === "function") tgt.form.submit();
        return;
      } else {
        var ins = (oskCaps && raw.length === 1 && raw >= "a" && raw <= "z") ? raw.toUpperCase() : raw;
        setNativeValue(tgt, cur + ins);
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
        if (e.key === "ArrowUp") { oskR = (oskR + oskRows.length - 1) % oskRows.length; oskC = Math.min(oskC, oskRows[oskR].length - 1); renderOSK(); e.preventDefault(); return; }
        if (e.key === "ArrowDown") { oskR = (oskR + 1) % oskRows.length; oskC = Math.min(oskC, oskRows[oskR].length - 1); renderOSK(); e.preventDefault(); return; }
        if (e.key === "ArrowLeft") { oskC = (oskC + oskRows[oskR].length - 1) % oskRows[oskR].length; renderOSK(); e.preventDefault(); return; }
        if (e.key === "ArrowRight") { oskC = (oskC + 1) % oskRows[oskR].length; renderOSK(); e.preventDefault(); return; }
        if (e.key === "Enter") { pressOskKey(oskRows[oskR][oskC]); e.preventDefault(); return; }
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
      } else if (e.key === "PageDown") {
        window.scrollBy({ top: Math.round(window.innerHeight * 0.6), behavior: "smooth" });
        e.preventDefault();
      } else if (e.key === "PageUp") {
        window.scrollBy({ top: -Math.round(window.innerHeight * 0.6), behavior: "smooth" });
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
})();
