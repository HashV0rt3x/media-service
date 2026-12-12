# Oqim design reference (from the Claude design canvas)

Source of truth for the admin UI redesign. Open any *.dc.html in a browser to view.
- Sidebar.dc.html, Logo.dc.html: shared components (imported by pages via <dc-import>)
- Login.dc.html (original), LoginGlass.dc.html (variant A), LoginShowcase.dc.html (variant B)
- canvas.json: board titles and sizes
These are mockups (static HTML/CSS), not production code: re-implement them in the
existing Go templates + htmx with the strict CSP (no inline styles/scripts).
