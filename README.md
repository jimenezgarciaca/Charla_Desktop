# Charla Desktop

Cliente de escritorio para [Matrix](https://matrix.org), sencillo y ligero, para Linux y Windows. Es el compañero de [Charla](https://github.com/jimenezgarciaca/Matrix-app) para Android.

Envía y recibe texto cifrado de extremo a extremo, con verificación mediante la clave de recuperación, historial, fotos de perfil, marcas de leído y buscador de salas y mensajes. Responde, edita y reacciona, con menciones, formato básico y selector de emojis. Envía y muestra imágenes, envía, abre y guarda archivos y avisa de los mensajes nuevos mientras está abierto.

## Descarga

Binarios en la release `ultima`: `charla-desktop-linux-amd64` y `charla-desktop-windows-amd64.exe`.

- Linux: necesita WebKitGTK 4.1 (`sudo apt install libwebkit2gtk-4.1-0`) y un llavero compatible con Secret Service, como GNOME Keyring. Compilado en Ubuntu 24.04.

- Windows: necesita WebView2, incluido en Windows 10 y 11 actualizados. El ejecutable no va firmado, así que SmartScreen avisa la primera vez.

## Datos en el equipo

Los mensajes, las fotos de perfil, las claves y el token de acceso se guardan en una base de datos cifrada con ChaCha20-Poly1305. La clave es aleatoria y está en el llavero del sistema. La contraseña no se guarda. Cerrar sesión lo borra todo.

Los adjuntos que esperan a enviarse se guardan cifrados y se borran al enviarlos o descartarlos. Las fotos JPEG, PNG y WebP se envían sin ubicación ni datos de la cámara; los GIF y los demás archivos, vídeos incluidos, conservan los suyos.

Dos excepciones al cifrado: «Abrir» un archivo deja una copia sin cifrar hasta que se cierra la app, y los avisos los guarda el propio sistema.

## Compilación

Go 1.26, un compilador de C y [Wails v2](https://wails.io), sin la CLI de Wails. Los pasos exactos están en `.github/scripts/build.sh`.

`prueba/synapse.sh` ejecuta la prueba de integración: arranca un Synapse temporal y contrasta el cifrado con matrix-js-sdk.

## Licencia

Apache 2.0. Ver `LICENSE`.

`internal/hicli` procede de [gomuks](https://github.com/gomuks/gomuks) y conserva su licencia MPL 2.0; los cambios están en `internal/hicli/ORIGEN.md`. El binario incluye [mautrix-go](https://github.com/mautrix/go) (MPL 2.0) y [SQLite3 Multiple Ciphers](https://github.com/utelle/SQLite3MultipleCiphers) (MIT). Los nombres de los emojis son de [emojibase](https://github.com/milesj/emojibase) (MIT).
