// Applies a stored theme while the page loads. index.html runs this in its head, before anything is painted: the app's
// own script is a module, which a browser runs after it has begun to paint. A file and not inline, which the content
// security policy forbids. The key and the values are those of src/composables/useTheme.ts; web/e2e/shell.spec.ts
// holds that the two agree.
try {
  const stored = localStorage.getItem('tonesmith.theme')
  if (stored === 'light' || stored === 'dark') {
    document.documentElement.dataset.theme = `tonesmith-${stored}`
  }
} catch {
  // Storage is unavailable: follow the device.
}
