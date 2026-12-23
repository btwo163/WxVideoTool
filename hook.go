package main

import (
	"net/http"
	"regexp"
	"strings"
)

const localCapPath = "/__wx_local_cap__"

var (
	cspNonceRe = regexp.MustCompile(`(?i)(?:'nonce-|nonce-)([^'";\s]+)`)
	headOpenRe = regexp.MustCompile(`(?i)<head[^>]*>`)
	headEndRe  = regexp.MustCompile(`(?i)</head>`)
)

func isInjectPath(path string) bool {
	p := strings.TrimRight(path, "/")
	switch p {
	case "/web/pages/feed", "/web/pages/home", "/web/pages/profile", "/web/pages/account/like":
		return true
	}
	return false
}

func extractCSPNonce(h http.Header) string {
	for _, k := range []string{"Content-Security-Policy", "Content-Security-Policy-Report-Only"} {
		val := h.Get(k)
		if val == "" {
			continue
		}
		if m := cspNonceRe.FindStringSubmatch(val); len(m) > 1 {
			return m[1]
		}
	}
	return ""
}

func injectHookIntoHTML(html, nonce string) string {
	attr := ""
	if nonce != "" {
		attr = ` nonce="` + nonce + `"`
	}
	tag := `<script` + attr + `>` + hookJS + `</script>`
	if loc := headOpenRe.FindStringIndex(html); loc != nil {
		return html[:loc[1]] + tag + html[loc[1]:]
	}
	if loc := headEndRe.FindStringIndex(html); loc != nil {
		return html[:loc[0]] + tag + html[loc[0]:]
	}
	return tag + html
}

const hookJS = `(function(){
  if (window.__wx_cap_installed__) return;
  window.__wx_cap_installed__ = true;

  var ENDPOINT = "/__wx_local_cap__";
  var seenCmd = {};
  var rawFetch = window.fetch ? window.fetch.bind(window) : null;
  var rawXhrOpen = window.XMLHttpRequest && XMLHttpRequest.prototype.open;
  var rawXhrSend = window.XMLHttpRequest && XMLHttpRequest.prototype.send;

  function postCap(obj) {
    try {
      var body = JSON.stringify(obj);
      if (rawFetch) {
        rawFetch(ENDPOINT, {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body: body,
          credentials: "same-origin"
        }).catch(function(){});
      } else if (rawXhrOpen && rawXhrSend) {
        var x = new XMLHttpRequest();
        rawXhrOpen.call(x, "POST", ENDPOINT, true);
        x.setRequestHeader("Content-Type", "application/json");
        rawXhrSend.call(x, body);
      }
    } catch (e) {}
  }

  function dbg(msg) {
    postCap({ __dbg: String(msg) });
  }

  function hasVideoHint(str) {
    if (!str) return false;
    return str.indexOf("decodeKey") !== -1 ||
           str.indexOf("decode_key") !== -1 ||
           str.indexOf("fullUrl") !== -1 ||
           str.indexOf("videoUrl") !== -1 ||
           str.indexOf("finder.video.qq.com") !== -1 ||
           str.indexOf("objectDesc") !== -1;
  }

  function inspectPayload(tag, val) {
    try {
      if (val == null) return;
      var s = (typeof val === "string") ? val : JSON.stringify(val);
      if (hasVideoHint(s)) {
        postCap({ __source: tag, __payload: s });
      }
    } catch (e) {}
  }

  function noteCmd(kind, name) {
    var k = kind + ":" + name;
    if (!seenCmd[k]) {
      seenCmd[k] = 1;
      dbg(k);
    }
  }

  function wrapBridge(bridge) {
    if (!bridge || bridge.__wx_cap_wrapped__) return false;
    bridge.__wx_cap_wrapped__ = true;
    dbg("bridge_wrapped");

    ["invoke", "call"].forEach(function(fnName) {
      var orig = bridge[fnName];
      if (typeof orig !== "function") return;
      bridge[fnName] = function(name, params, cb) {
        try { noteCmd(fnName, name); } catch (e) {}
        var wrappedCb = cb;
        if (typeof cb === "function") {
          wrappedCb = function(res) {
            try { inspectPayload(fnName + ":" + name, res); } catch (e) {}
            return cb.apply(this, arguments);
          };
        }
        return orig.call(this, name, params, wrappedCb);
      };
    });

    if (typeof bridge.on === "function") {
      var origOn = bridge.on;
      bridge.on = function(name, cb) {
        try { noteCmd("on", name); } catch (e) {}
        var wrappedCb = cb;
        if (typeof cb === "function") {
          wrappedCb = function(res) {
            try { inspectPayload("on:" + name, res); } catch (e) {}
            return cb.apply(this, arguments);
          };
        }
        return origOn.call(this, name, wrappedCb);
      };
    }
    return true;
  }

  if (!wrapBridge(window.WeixinJSBridge)) {
    try {
      var _wb = window.WeixinJSBridge;
      Object.defineProperty(window, "WeixinJSBridge", {
        configurable: true,
        enumerable: true,
        get: function() { return _wb; },
        set: function(v) {
          _wb = v;
          try { wrapBridge(v); } catch (e) {}
        }
      });
    } catch (e) {}
    document.addEventListener("WeixinJSBridgeReady", function() {
      wrapBridge(window.WeixinJSBridge);
    }, false);
    var tries = 0;
    var timer = setInterval(function() {
      tries++;
      if (wrapBridge(window.WeixinJSBridge) || tries > 100) {
        clearInterval(timer);
      }
    }, 100);
  }

  if (rawFetch) {
    window.fetch = function(input, init) {
      var u = "";
      try { u = (typeof input === "string") ? input : (input && input.url) || ""; } catch (e) {}
      var p = rawFetch.apply(this, arguments);
      if (u && u.indexOf(ENDPOINT) === -1) {
        p.then(function(resp) {
          try {
            var ct = (resp.headers && resp.headers.get("content-type")) || "";
            if (ct.indexOf("json") !== -1 || ct.indexOf("text") !== -1) {
              resp.clone().text().then(function(t) { inspectPayload("fetch:" + u.split("?")[0], t); }).catch(function(){});
            }
          } catch (e) {}
        }).catch(function(){});
      }
      return p;
    };
  }

  if (rawXhrOpen && rawXhrSend) {
    XMLHttpRequest.prototype.open = function(method, url) {
      this.__wx_url__ = url || "";
      return rawXhrOpen.apply(this, arguments);
    };
    XMLHttpRequest.prototype.send = function() {
      var self = this;
      if (self.__wx_url__ && self.__wx_url__.indexOf(ENDPOINT) === -1) {
        self.addEventListener("load", function() {
          try {
            if (!self.responseType || self.responseType === "text" || self.responseType === "json") {
              var txt = (self.responseType === "json") ? self.response : self.responseText;
              inspectPayload("xhr:" + String(self.__wx_url__).split("?")[0], txt);
            }
          } catch (e) {}
        });
      }
      return rawXhrSend.apply(this, arguments);
    };
  }

  dbg("hook_loaded:" + location.pathname);
})();`
