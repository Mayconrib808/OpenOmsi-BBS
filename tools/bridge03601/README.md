# Integração da Bridge 2.2.3.4

A árvore testada é `cbff3d98a5d781cc9446ca0721c1807a717a285f`. As bases são a Bridge `4d4ada3423370b9287415e9584d0b596d8d65994` e o openOMSI v0.3.60.1 `426053f53d7eee6cd670a175e8507aa4b2b0b5a4`. Os arquivos de modelo dos ônibus não são redistribuídos.

O arquivo overlay.txt usa o formato de git update-index para reaproveitar blobs idênticos do primeiro pai. Os fragmentos contêm somente o restante do diff binário do Git. Para inspecionar as resoluções em texto, execute no diretório deste arquivo

```sh
cat resolution-*.b64 | base64 -d | gzip -dc > /tmp/resolutions.patch
git apply --stat /tmp/resolutions.patch
```

O fluxo compara as árvores antes e depois da aplicação e cria um commit com os dois pais. A compilação e os testes usam o código desse commit. Nenhuma etapa publica no canal estável.
