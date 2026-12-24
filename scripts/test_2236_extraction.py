"""Exercise startup of the compiled Setup in synthetic archive directories on Windows."""
import ctypes as c
from ctypes import wintypes as w
from hashlib import sha256
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import time

ui = c.WinDLL("user32")
visitor = c.WINFUNCTYPE(w.BOOL, w.HWND, w.LPARAM)
ui.EnumWindows.argtypes = [visitor, w.LPARAM]
ui.EnumChildWindows.argtypes = [w.HWND, visitor, w.LPARAM]
ui.GetWindowThreadProcessId.argtypes = [w.HWND, c.POINTER(w.DWORD)]
ui.GetClassNameW.argtypes = [w.HWND, w.LPWSTR, c.c_int]
ui.SendMessageW.argtypes = [w.HWND, w.UINT, w.WPARAM, w.LPARAM]
ui.PostMessageW.argtypes = [w.HWND, w.UINT, w.WPARAM, w.LPARAM]

warnings = {
    "pt": "Extraia os arquivos antes de continuar!",
    "en": "Extract all files before continuing!",
    "de": "Entpacke zuerst alle Dateien!",
    "es": "¡Extrae todos los archivos antes de continuar!",
    "fr": "Extrayez tous les fichiers avant de continuer !",
    "ru": "Сначала распакуйте все файлы!",
}


def dialog_for(process):
    dialogs = []

    @visitor
    def collect(hwnd, _):
        pid = w.DWORD()
        ui.GetWindowThreadProcessId(hwnd, c.byref(pid))
        if pid.value == process.pid:
            name = c.create_unicode_buffer(64)
            ui.GetClassNameW(hwnd, name, len(name))
            if name.value == "#32770":
                dialogs.append(hwnd)
        return True

    ui.EnumWindows(collect, 0)
    return next(iter(dialogs), None)


def read_dialog(dialog):
    labels = []
    buttons = []

    @visitor
    def collect(hwnd, _):
        buf = c.create_unicode_buffer(4096)
        ui.SendMessageW(hwnd, 0xD, len(buf), c.addressof(buf))  # WM_GETTEXT
        labels.append(buf.value)
        kind = c.create_unicode_buffer(64)
        ui.GetClassNameW(hwnd, kind, len(kind))
        if kind.value.lower() == "button":
            buttons.append(hwnd)
        return True

    ui.EnumChildWindows(dialog, collect, 0)
    return "\n".join(labels), buttons


def snapshot(root):
    return {p.relative_to(root): sha256(p.read_bytes()).hexdigest() if p.is_file() else None
            for p in root.rglob("*")}


def check(exe, archive, lang):
    with tempfile.TemporaryDirectory() as path:
        root = Path(path)
        folder = root / archive / "Bridge"
        local = root / "settings"
        folder.mkdir(parents=True)
        local.mkdir()
        if archive:
            (folder / "app").mkdir()  # Partial extraction alone must not bypass the warning.
        if lang:
            cache = local / "OpenOmsi-BBS"
            cache.mkdir()
            (cache / "bridge.ini").write_text(
                f"language={lang}\nroot={root}\nopenomsi={root / 'openomsi.exe'}\n", encoding="utf-8")
        else:
            primary = c.windll.kernel32.GetUserDefaultUILanguage() & 0x3FF
            lang = {7: "de", 9: "en", 10: "es", 12: "fr", 25: "ru"}.get(primary, "pt")
        setup = folder / "Setup.exe"
        shutil.copy2(exe, setup)
        env = dict(os.environ, TEMP=path, TMP=path, LOCALAPPDATA=str(local), APPDATA=str(local))
        before = snapshot(root)
        child = subprocess.Popen([str(setup)], cwd=folder, env=env)
        try:
            end = time.monotonic() + 10
            while child.poll() is None and time.monotonic() < end:
                dialog = dialog_for(child)
                if dialog:
                    body, buttons = read_dialog(dialog)
                    if warnings[lang] in body and "Setup.exe" in body and len(buttons) == 1:
                        # Windows can assign IDCANCEL to a single OK button.
                        # Identify it by its native control class, independent of language.
                        assert ui.PostMessageW(buttons[0], 0xF5, 0, 0)  # BM_CLICK
                        try:
                            child.wait(timeout=2)
                        except subprocess.TimeoutExpired:
                            if dialog_for(child) == dialog:
                                assert ui.PostMessageW(dialog, 0x10, 0, 0)  # WM_CLOSE
                        break
                time.sleep(0.08)
            else:
                raise AssertionError(f"Missing extraction warning for {archive!r} ({lang})")
            assert child.wait(timeout=5) == 1
            assert before == snapshot(root), "Blocked startup modified the package or user settings"
            print("Blocked without writing files", archive or "standalone", lang)
        finally:
            if child.poll() is None:
                child.kill()
                child.wait()


if __name__ == "__main__":
    binary = Path(sys.argv[1]).resolve(strict=True)
    for name, language in zip(("Rar$EXa714", "7zO51C.tmp", "Temp1_bridge.zip",
                               "8901_bridge.zip.fff", "Rar$DI002", "7zE714.tmp"), warnings, strict=True):
        check(binary, name, language)
    check(binary, "", None)
