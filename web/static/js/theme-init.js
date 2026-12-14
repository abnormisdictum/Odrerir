// Runs before the page paints, so there is no flash of the wrong theme.
(function () {
  var d = document.documentElement;
  try {
    var t = localStorage.getItem("odrerir.theme");
    var a = localStorage.getItem("odrerir.accent");
    if (t === "light" || t === "dark") d.setAttribute("data-theme", t);
    if (a && /^[a-z]{1,20}$/.test(a)) d.setAttribute("data-accent", a);
  } catch (e) { /* storage blocked: use defaults */ }
})();
