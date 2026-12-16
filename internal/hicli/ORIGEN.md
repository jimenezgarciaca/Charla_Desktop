# Origen

Este directorio es una copia recortada de `pkg/hicli` de [gomuks](https://github.com/gomuks/gomuks), etiqueta `v0.2611.1` (commit `5d21e2c7b31aabbba30efdd33f5882d99972e00e`), de Tulir Asokan y colaboradores. Licencia MPL 2.0, en `LICENSE`. El resto de gomuks, con licencia AGPL 3.0, no se usa.

No se sigue al proyecto original. Cambios:

- Eliminado: órdenes que empiezan por `/`, API JSON, versión WebAssembly, HTML para la interfaz, Markdown, arcoíris y perfiles por mensaje.

- Envío: no hay forma de pedir que un mensaje vaya sin cifrar en una sala cifrada.

- Claves de mensajes: las que no se encuentran en la copia del servidor se vuelven a buscar al conectar y cada cinco minutos. El original no las volvía a buscar.

- Mensajes que no han llegado al servidor: se pueden consultar y borrar.

- Reenvío: si el primer intento falló antes de cifrar, el mensaje se cifra con su tipo. El original usaba `m.room.encrypted` y nadie podía leerlo. Además, un mensaje escrito antes de que la sala se cifrara no se reenvía en claro.

- Ediciones: incluyen el texto alternativo que pide la especificación de Matrix.
