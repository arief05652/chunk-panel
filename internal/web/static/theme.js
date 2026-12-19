(function () {
  var key = "chunk-panel-theme";
  var root = document.documentElement;
  var saved = null;
  try {
    saved = window.localStorage.getItem(key);
  } catch (e) {
    saved = null;
  }
  var dark = saved === "dark" || (saved !== "light" && window.matchMedia && window.matchMedia("(prefers-color-scheme: dark)").matches);
  root.classList.toggle("dark", dark);
})();
