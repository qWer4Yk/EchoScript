#!/usr/bin/env bash
set -euo pipefail

VERSION="${1:-0.1.0}"
ARCH="amd64"
PACKAGE="echoscript"
BUILD_DIR="dist/deb_build"
PKG_DIR="${BUILD_DIR}/${PACKAGE}_${VERSION}_${ARCH}"

echo "==> Создание .deb пакета для EchoScript v${VERSION} (${ARCH})..."

if [ ! -f "build/bin/EchoScript" ]; then
    echo "Ошибка: исполняемый файл build/bin/EchoScript не найден. Сначала выполните 'make build'." >&2
    exit 1
fi

rm -rf "${BUILD_DIR}"
mkdir -p "${PKG_DIR}/DEBIAN"
mkdir -p "${PKG_DIR}/usr/bin"
mkdir -p "${PKG_DIR}/usr/share/applications"
mkdir -p "${PKG_DIR}/usr/share/pixmaps"

# 1. Бинарник
cp "build/bin/EchoScript" "${PKG_DIR}/usr/bin/echoscript"
chmod 755 "${PKG_DIR}/usr/bin/echoscript"

# 2. Иконка
if [ -f "build/appicon.png" ]; then
    cp "build/appicon.png" "${PKG_DIR}/usr/share/pixmaps/echoscript.png"
    chmod 644 "${PKG_DIR}/usr/share/pixmaps/echoscript.png"
fi

# 3. .desktop файл
cat << 'EOF' > "${PKG_DIR}/usr/share/applications/echoscript.desktop"
[Desktop Entry]
Name=EchoScript
Comment=Локальная транскрибация аудио с Whisper и Ollama
Exec=/usr/bin/echoscript
Icon=echoscript
Terminal=false
Type=Application
Categories=AudioVideo;Audio;Utility;
StartupWMClass=EchoScript
EOF
chmod 644 "${PKG_DIR}/usr/share/applications/echoscript.desktop"

# 4. DEBIAN/control
cat << EOF > "${PKG_DIR}/DEBIAN/control"
Package: ${PACKAGE}
Version: ${VERSION}
Architecture: ${ARCH}
Maintainer: EchoScript Team <info@echoscript.local>
Depends: libc6, libgtk-3-0, libwebkit2gtk-4.1-0 | libwebkit2gtk-4.0-37
Section: utils
Priority: optional
Description: EchoScript — кроссплатформенное приложение для локальной транскрибации речи с Whisper и AI-саммаризацией
EOF

# 5. Сборка пакета
mkdir -p dist
dpkg-deb --build --root-owner-group "${PKG_DIR}" "dist/${PACKAGE}_${VERSION}_${ARCH}.deb"
rm -rf "${BUILD_DIR}"

echo "==> Пакет успешно создан: dist/${PACKAGE}_${VERSION}_${ARCH}.deb"
