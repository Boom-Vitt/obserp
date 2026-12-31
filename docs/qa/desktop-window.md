# Check native macOS window controls

Use the desktop bundle built from the issue #702 fix with sample data. Do not
modify a signed application or an existing installation to perform this check.

1. Open the desktop app. Confirm that it starts in a normal titled window.
2. Click the green window button. Confirm that the window enters native full
   screen in its own macOS Space.
3. Reveal the title bar and click the green button again. Confirm that the
   window returns to its previous size.
4. Press Control+Command+F twice. Confirm that the window enters and exits
   native full screen. Repeat through **View > Toggle Full Screen**.
5. Hold Option and click the green button. Confirm that the window zooms and
   restores without entering full screen.
6. Drag each window edge or corner. Confirm that the window resizes freely,
   stops shrinking at 720 by 520, and can grow beyond its initial 1280 by 800.
7. Focus a sample text field. Confirm that Command+A, Command+C, and Command+V
   still work through the native Edit menu.

The portable Go regression test checks the actual shell options passed to
Wails, including a non-nil macOS configuration. Wails 2.17.1 leaves its native
zoom button disabled when that configuration is nil. The desktop-tagged macOS
test checks the native menu and its shortcut without starting ERP services.
These tests do not prove the interactive controls on a physical Mac. Record
the bundle revision, macOS version, and results when performing this check.
