# Central do jogador do OpenOmsi BBS

O Setup contém a interface nativa nos seis idiomas. O serviço separado guarda as solicitações e fornece o painel de administração em português. O repositório e os artefatos de compilação contêm somente código e testes. Nunca inclua credenciais, perfis, relatos de jogadores ou exportações reais em commits, issues, capturas ou artefatos públicos.

## O que o jogador vê

Em **Sugestões**, escreva o título e a descrição. Sem servidor configurado, o botão **Salvar rascunho** guarda o texto localmente. O botão **Enviar agora** deixa o envio sob o controle do jogador quando a conexão estiver disponível. Se a conexão cair, tente de novo pelo mesmo pedido. O protocolo é mantido.

Em **Meus pedidos**, use os controles de navegação para consultar pedidos anteriores. Ao abrir a aba, o Setup consulta o pedido selecionado que já tem recibo. **Atualizar status** consulta o pedido em exibição. O jogador pode excluir seu pedido. Uma exclusão de pedido enviado só termina após contato com o servidor.

| Decisão na equipe | O que aparece no Setup |
| --- | --- |
| Aguardando confirmação do servidor | Aguardando envio |
| Recebimento confirmado | Em análise |
| Aceitar e planejar | Planejada |
| Em desenvolvimento | Em desenvolvimento |
| Inclusão com versão publicada | Incluída na versão, seguida pelo número |
| Recusa com justificativa | Recusada, com a mensagem da equipe |

A inclusão na versão é confirmada pelo responsável depois de publicar a atualização. Um número de versão digitado no painel não publica o jogo. Quando outra aba já mudou o pedido, atualize a lista antes de salvar uma nova decisão.

## Diagnósticos e privacidade

- A opção vem desligada. O jogador confere o destino e o exemplo antes de aceitar. O consentimento vale para uma instalação e um destino HTTPS. Alterar o domínio exige novo consentimento.
- A notificação automática contém protocolo aleatório, tipo, versão, idioma, etapa e código de uma lista fechada. O Setup tenta transmitir falhas reconhecidas ao ocorrerem ou na próxima abertura. Os adaptadores registram localmente para envio posterior pelo Setup. A fila descarta falhas com mais de sete dias. Há limite local de cinco falhas em 24 horas, com supressão de repetidas.
- Ao desativar, o Setup exclui os envios automáticos pendentes. Para apagar algo já entregue, exclua o pedido em **Meus pedidos**. As cópias locais ficam no perfil do Windows. Sem o recibo privado do dispositivo, o jogador perde o acesso ao pedido. Preserve a pasta de dados ao migrar o computador.
- Os logs completos, arquivos INI e ODR, caminhos, mensagens de exceções e dados de autenticação ficam fora do envio automático. A função manual **Coletar logs** continua separada. Uma sugestão pode conter informações que o jogador digitou voluntariamente.
- O serviço usa o endereço da conexão para limitar requisições. A tabela não armazena IP nem chaves de acesso em texto puro. Mantenha o registro de corpos e cabeçalhos desligado também no provedor. A limpeza diária expira falhas após 90 dias e ideias após 365 dias desde a última decisão.
- **Exportar relatório** baixa apenas o pedido selecionado em JSON, com a última decisão salva. Confira o texto antes de compartilhar o arquivo. A equipe pode anexar esse arquivo em uma conversa para análise. Nenhuma integração dá acesso automático a conversas do ChatGPT.

## Teste local sem conta de hospedagem

A partir de `support/`, com Node 24, execute os comandos abaixo.

```sh
node --test worker.test.mjs
node local.mjs
```

Abra o endereço de loopback mostrado no terminal. Use a chave temporária exibida logo abaixo. Tudo nessa instância está em memória. Os seis exemplos são fictícios. Encerrar o processo apaga o banco de teste. Use `node local.mjs --empty` para iniciar sem exemplos.

O fluxo de integração testa o cliente Go por TLS com a mesma API e um banco temporário. O teste do navegador exercita busca, decisão, recusa, versão, conteúdo não confiável e exportação. Com Wrangler 4 disponível no PATH em Linux, `python support/test_local_worker.py` a partir da raiz usa uma cópia temporária do serviço e o D1 local. Nenhum desses testes precisa de senha real.

## Serviço da versão 2.2.3.6

A distribuição aponta para um Worker dedicado na conta do projeto. Ele usa um banco SQLite privado em um Durable Object, separado da distribuição de atualizações. O acesso da equipe passa pelo painel privado do proprietário. O botão **Limpar concluídos** no Setup pede confirmação e exclui os pedidos entregues ou recusados. Mantém os rascunhos, os pedidos abertos e as exclusões que o servidor não confirmou.

## Alternativa para hospedar uma instância própria com D1

A versão candidata sem destino funciona com rascunhos. A prévia privada da interface é independente. Não use a URL da prévia como endereço de suporte.

1. Na conta Cloudflare responsável pelos relatos, reserve um Worker e um D1 exclusivos. A partir de `support/`, autentique o Wrangler na conta escolhida e execute `wrangler d1 create openomsi-support`.
2. Copie `wrangler.example.json` para `wrangler.json`. Preencha o ID do banco e escolha um identificador de limite de requisições exclusivo na conta. O arquivo local está ignorado pelo Git. Use um ambiente de homologação separado para testes.
3. Inicialize o esquema com `wrangler d1 execute openomsi-support --remote --file=schema.sql`. Confira se o banco selecionado é o recém-criado.
4. Publique a API e os arquivos de `public/` juntos com `wrangler deploy`. Até configurar o segredo, as chamadas da API retornam HTTP 503. Use `wrangler secret put ADMIN_KEY` e digite uma chave aleatória de pelo menos 32 bytes gerada por um gerenciador de senhas. Guarde-a no gerenciador. A chave fica no servidor e na memória da aba do administrador. Nunca passe a chave para o Setup, para o GitHub ou para o endereço da página.
5. Abra a raiz HTTPS do serviço. Confirme que o painel exige a chave, que a consulta administrativa sem chave recebe HTTP 401 e que os arquivos desejados são servidos pelo Worker. Uma camada adicional de acesso ao painel deve manter as rotas de jogadores disponíveis ao Setup.
6. Para uma compilação própria, ajuste a origem fixada no script de compilação e o valor de `OPENOMSI_SUPPORT_ORIGIN` com a origem HTTPS conferida, sem caminho nem barra final. A variável recebe apenas a URL. Crie uma nova candidata na branch de compilação com a marca `[candidate]` na mensagem de commit. O domínio é incorporado ao Setup e aos dois adaptadores.
7. Faça uma sugestão de homologação, acompanhe a decisão, teste a exclusão e simule uma falha com e sem consentimento. Confirme o funcionamento da limpeza diária. Depois de alterar a origem, repita os testes da candidata antes de distribuir.

## Referências de implantação

- [Comandos do D1](https://developers.cloudflare.com/workers/wrangler/commands/d1/)
- [Limite de requisições](https://developers.cloudflare.com/workers/runtime-apis/bindings/rate-limit/)
- [Segredos de execução](https://developers.cloudflare.com/workers/configuration/secrets/)
