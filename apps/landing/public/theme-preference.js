// SPDX-License-Identifier: Elastic-2.0

// Runs in the head before the first paint. It copies the stored color mode choice to the html
// element, so the color mode control shows the icon of the choice and not of the default. The key
// is the one the UI library uses (`storageKey` of its color mode). Anything but light and dark
// means system.
;(function () {
  var choice = 'system'
  try {
    var stored = window.localStorage.getItem('ui-color-mode')
    if (stored === 'light' || stored === 'dark') choice = stored
  } catch (error) {
    // Storage can be blocked. The default is system.
  }
  document.documentElement.setAttribute('data-theme-preference', choice)
})()
