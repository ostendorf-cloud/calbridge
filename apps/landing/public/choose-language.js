// SPDX-License-Identifier: Elastic-2.0

// The root address has no content. This script sends the visitor to a language: the choice stored by
// the language switch first, then the language of the browser, then English. Without a script the
// page shows a link for each language. Keep the codes in step with shared/settings.ts.
;(function () {
  try {
    var languages = ['en-US', 'de-DE']
    var stored = document.cookie.match(/(?:^|; )calbridge_locale=([^;]+)/)
    var target = stored ? decodeURIComponent(stored[1]) : ''
    if (languages.indexOf(target) === -1) {
      target = languages[0]
      var preferred =
        navigator.languages && navigator.languages.length ? navigator.languages : [navigator.language]
      for (var i = 0; i < preferred.length; i++) {
        var tag = String(preferred[i]).toLowerCase()
        var match = languages.filter(function (code) {
          return code.toLowerCase() === tag || code.slice(0, 2).toLowerCase() === tag.slice(0, 2)
        })[0]
        if (match) {
          target = match
          break
        }
      }
    }
    // The site may live below a path: the script sits at the root of the site.
    var base = new URL(document.currentScript.src).pathname.replace(/choose-language\.js$/, '')
    window.location.replace(base + target + window.location.search + window.location.hash)
  } catch (error) {
    // The links on the page still work.
  }
})()
