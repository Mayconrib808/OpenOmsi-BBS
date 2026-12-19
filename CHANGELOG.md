# 2.2.3.5.1 — candidato (não publicado)

## OpenOMSI
- Atualização das tabelas e da demanda de passageiros nos pontos após qualquer alteração manual de horário, sem alterar o avanço normal do relógio. Preserva os passageiros que estão dentro de um ônibus.
- Regulagem independente da resposta e zona morta dos pedais do acelerador, freio e embreagem. Mantém a configuração original por padrão.
- Intensidade da frenagem ajustável de 25% a 200% para o freio de serviço, incluindo teclado, mouse e volante. Travas automáticas continuam independentes.
- Corrige a gravação duplicada das preferências de passageiros no launcher.

## Bridge
- Atualização candidata do jogo, servidor P18 e launcher. HostAgent e CompanyHost P18 reconhecem o novo executável; os hosts de protocolos anteriores permanecem intactos.
- Publicação depende dos testes de compilação, instalação e jogabilidade.

# 2.2.3.5 — candidato de manutenção

- Setup redesenhado, com imagem nova, tipografia e controles mais consistentes.
- Download do cooperativo por lotes de partes verificadas e arquivo temporário em disco.
- Restauração com backup em disco; preservação de cópias quando a recuperação falhar.
- Correções no diretório, inicialização sob demanda, reconexão de mapas e monitor de viagens.
- Correções na seleção de carros, acessibilidade e variantes de voz.
- Compatibilidade preservada com OpenOmsi 0.3.60.1 / P18.
- Publicação condicionada aos testes Windows, evidência de jogabilidade cooperativa e assinatura oficial.

# 2.2.3.4 Hotfix 2

## OpenOMSI 0.3.60.1

- Removido o som de moeda dos agradecimentos em português, inclusive quando o arquivo antigo continua na pasta.
- Corrigida a exibição do elevador auxiliar para o motorista e demais jogadores.
- O registro do jogo detalha falhas ao carregar veículos do trânsito. A configuração do mapa permanece igual.

## Bridge e Setup

- Atualização conjunta do jogo, servidor e reconhecimento do novo executável pelo HostAgent e CompanyHost. Mantida a correção de inicialização do Hotfix 1.

# 2.2.3.4 Hotfix 1

- O HostAgent e o CompanyHost reconhecem o servidor instalado sem abrir o jogo para consultar a versão ou a ajuda a cada viagem.
- O BCS pode consultar a versão do pacote oficial da Bridge sem abrir o jogo.
- Corrigida a identificação da 0.3.60.1 para o compartilhamento de ônibus. Jogo, launcher e servidores anteriores preservados.

# 2.2.3.4 — openOMSI 0.3.60.1

- Base 0.3.60.1 com o Launcher para Windows da linha 0.3.60. Os gestos, a reação à lotação e as conexões entre linhas usam os controles oficiais. As opções de acessibilidade da Bridge continuam disponíveis.
- Quando a cadeira de rodas precisa passar, passageiros em pé podem ocupar um assento livre ou ceder espaço no corredor, mesmo quando todos os pontos em pé ficam perto da vaga.
- O localizador reconhece a porta central e a vaga junto ao banco retrátil nas variantes Mercedes e Volkswagen. A plataforma auxiliar vence o degrau.
- Atualize o jogo e o servidor juntos para o protocolo 18. Os perfis anteriores ficam separados. As viagens BCS usam o perfil de teclado e controles salvo no openOMSI.

# 2.0.5-dev.4 — servidor oficial selecionável

- HostAgent e CompanyHost passam a adaptar servidores oficiais compatíveis com o protocolo 6, incluindo a 0.2.23, sem alterar ou recompilar o executável oficial.
- Atualizar o servidor passa a ser: parar o agente, selecionar o EXE da nova pasta extraída e salvar/iniciar. Mapas, diretório, chave e JSON são preservados.
- Ônibus privados ou ausentes no host continuam livres. A adaptação usa o substituto nativo e mantém os nomes reais dos modelos enviados aos colegas.
- Conexões UDP/WebSocket e túneis passam a pertencer a cada mapa; abrir ou fechar outro mapa não encerra suas conexões.
- Mantém a correção da espera completa do servidor automático da dev.3. O servidor incluído é reaproveitado, sem nova compilação Rust.
- Teste automatizado de execução com o binário oficial 0.2.23 e conteúdo sintético; viagem completa no BCS permanece pendente.

# 2.0.5-dev.3 — espera do servidor automático

- A entrada da viagem usa o limite completo de inicialização do servidor. Um contexto externo de 12 segundos interrompia a espera antes dos 15 minutos definidos pela bridge.
- Cancelamento do chamador continua respeitado; servidores já online entram imediatamente.
- O servidor incluído e seus hashes são os mesmos da 2.0.5-dev.2. Não há recompilação Rust nesta correção.
# 2.0.5-dev.2 — servidor 0.2.20 com ônibus livres

- Atualiza o servidor incluído para openOMSI 0.2.20-bbs-free2, mantendo ônibus privados livres e substitutos opcionais.
- Inclui a correção oficial da população perto dos jogadores, já presente na base 0.2.20.
- Incorpora a correção upstream #1964: destinos/viagens previstos nos pontos são atualizados a cada minuto do jogo.
- Incorpora a correção upstream #1970: tráfego e tabela acompanham o relógio do servidor e seus ajustes de horário.
- Mantém o protocolo 6, a seleção persistente do servidor, mapas, diretório online e perfil JSON.
- Explica quando um executável externo não anuncia o suporte a ônibus livres exigido pela integração.

# 2.0.5-dev.1 — seleção do servidor dedicado

- Libera o campo de caminho e o botão Procurar do servidor no HostAgent.
- Mantém o servidor escolhido ao reabrir o agente, iniciar em segundo plano e atualizar a pasta do pacote.
- Escolher novamente o servidor incluído restaura sua atualização automática junto do pacote.
- Preserva os mapas, credenciais, relógio, diretório online e a verificação de protocolo/ônibus livres.
- O servidor nativo incluído continua sendo 0.2.11-bbs-free1. Esta versão de teste não atualiza a base para 0.2.20 nem corrige a simulação de passageiros.

# 2.0.4 — timetable matching hotfix

- Corrige viagens em TTPs com `[station_typ2]` quando o BCS acrescenta qualificadores ao destino, como `Rathausmarkt (Terminus 109)` no HafenCity.
- Rotas do BCS com vários trechos separados por ` - ` passam a usar o primeiro e o último ponto como endpoints físicos, em vez de tratar todo o restante da rota como um único destino.
- Quando a linha e o Umlauf já selecionaram o timetable correto, uma única viagem carregada no horário exato do BCS pode ser usada mesmo que o nome textual da rota/TTP seja diferente, desde que o TTP confirme a mesma linha e não existam endpoints físicos contraditórios.
- Rótulos de linha como `Linie 184` são compatíveis com TTPs que registram apenas `184`, usando comparação por token exato e não substring livre.
- O caso real do Ruhrau V2 (`Linie 184`, `4. Mo. - Fr. (DB/Solo)`, `22:59`, `184 - Bergische Kaserne`) ganhou regressão automatizada, junto de testes que mantêm horários duplicados ambíguos e endpoints físicos incompatíveis bloqueados.
- O horário do TTP mantém seus segundos originais quando o BCS fornece apenas `HH:MM`, evitando deslocamentos artificiais de poucos segundos.

# 2.0.3 dev3 — ônibus dos jogadores livres

- Remove o bloqueio da bridge quando o ônibus escolhido no BCS não está na lista ou na instalação do host, também na conferência imediatamente antes de abrir o jogo.
- Permite configurar e iniciar mapas com a lista de substitutos vazia. A antiga frota vira uma preferência opcional de modelos substitutos, sem autorizar ou expulsar jogadores.
- Inclui um servidor derivado do openOMSI 0.2.11 com modo livre. O HostAgent o seleciona automaticamente, inclusive em configurações anteriores. Clientes continuam usando o protocolo 6 original.
- O servidor não oferece uma lista restrita ao cliente nem expulsa quem usa outro ônibus. Quando falta o modelo remoto no host, tenta um substituto local; não muda o ônibus do dono nem transfere arquivos privados.
- Preserva servidor automático, opções por mapa, relógio, clima do primeiro pedido, próxima viagem e auxiliar BCS da dev2.

# 2.0.3-dev.2 — identificação do auxiliar e análise do Defender

- Auxiliar com produto, autor, versão, descrição e ícone nas propriedades do Windows; conserva símbolos e identificação normal da compilação Go.
- Setup reconhece o auxiliar da dev1 para atualização e restaura o arquivo anterior em falhas de ativação.
- Mantém o código/protocolo do auxiliar, a abertura sem CMD e todas as funções da dev1, incluindo servidor automático, mapas, perfil, próxima viagem e clima.
- Testes com os bytes reais do auxiliar anterior, leitura de versão pela API nativa e comunicação com DLL sintética.
- Publicação exige análise do ZIP e dos seis executáveis pelo Defender com nuvem e proteção em tempo real ativas. Um resultado limpo no CI não confirma o fim do bloqueio no computador afetado; veja `docs/ANTIVIRUS.md`.

# 2.0.3-dev.1 — próxima viagem, clima e painel BCS

- Mantém a observação da próxima seleção por até 15 minutos após a conclusão e saída do jogo; confirma a transferência entre chamadas concorrentes e ignora conclusões duplicadas.
- Transfere o clima recente da situação do BCS. O servidor automático usa o clima do primeiro pedido de um novo mundo, sem alterar uma sessão ocupada. Atualize o agente e o serviço de `relay/` para essa transferência.
- Confirmação inicial compatível com UTF-16BE, UTF-16LE e UTF-8, capturada antes das janelas e sem perder respostas rápidas.
- Auxiliar de 32 bits sem console; mantém a comunicação por pipes e as janelas da DLL. O auxiliar da 2.0.1/dev.4 pode ser atualizado pelo Setup.
- Testes de regressão e teste nativo Windows das janelas da facade. Teste real das três correções continua necessário; veja `docs/releases/v2.0.3-dev.1.md`.

# 2.0.2-dev.4 — servidor automático

- Painel HostAgent com mapas instalados, importação do JSON atual, frota em lote e opções independentes por mapa.
- Servidores dedicados iniciados por pedido dos jogadores, reaproveitando pedidos simultâneos e fechando mapas vazios após o tempo configurado.
- Perfil online em URL fixa, com publicação automática dos novos endereços de túnel após verificação do servidor.
- Inicialização opcional ao entrar no Windows e interface PT/EN/DE. Inclui o serviço de diretório e o guia `docs/AUTO_HOST.md`.
- Multiplayer permissivo preservado: arquivos locais e hashes não bloqueiam a entrada. Perfis antigos sem diretório continuam no modo manual.
- A configuração inicial do serviço HTTPS e o teste real com dois jogadores ainda são necessários.

# 2.0.2-dev.2 — histórico: inicialização e conteúdo da empresa

- CompanyHost cria `server.cfg` quando ausente, já com mapa, relógio e frota do perfil. Configurações existentes, incluindo portas e limite de jogadores, são preservadas.
- A conferência ignora `*.osn.owt` e `*.osn_<x>_<y>.dds` na raiz do mapa, inclusive registros de perfis antigos. O `timezone.txt` real continua sendo verificado; cópias chamadas `timezone.txt.backup.txt` e `Holidays.txt.backup.txt` ficam fora do inventário.
- Alterações de sessão em `Holidays.txt`, arquivos `.bus`, scripts `.osc` e listas de variáveis podem usar o original do BBS como referência: o caminho precisa constar em `BBS_Backups.txt` e a cópia `.backup` precisa ter exatamente o SHA-256 cadastrado. Arquivos ausentes, backups diferentes e alterações em modelos, pinturas, horários ou fuso continuam bloqueando.
- Setup 9 → 3 permite revisar inclusões, remoções e hashes do inventário, preservando os dados da empresa e uma cópia do JSON anterior. A revisão do administrador exige os bytes atuais exatos.
- Relatórios idênticos de uma pasta não se repetem por modelo de ônibus; o assistente também evita cadastrar a mesma pasta de frota novamente na sessão.
- Testes cobrem a primeira configuração, situações salvas, fuso, alterações com/sem original comprovado, inventários BBS UTF-16 e atualização do perfil. A viagem real com o Solaris permanece pendente de teste no jogo.

# 2.0.2-dev.1 — preparação da 2.0.2

- Seleção de português, inglês e alemão na janela do Setup. A interface muda sem apagar os campos; o idioma é salvo junto com a configuração ao usar Salvar e ativar.
- Multiplayer identificado como opcional. Perfil e nome ficam desabilitados quando a opção está desligada, com orientação explícita de que podem ficar vazios.
- Arte do projeto no cabeçalho e ícone incorporado ao Setup.exe, à janela e à barra de tarefas.
- Verificação dos recursos incorporados e teste nativo dos idiomas e controles no Windows, com capturas para revisão visual.
- Revisão da descoberta do site e da interface de semáforos do OpenOMSI 0.2.14. Não foi identificado bloqueio público de rastreamento nas páginas verificadas; o motivo exato da indexação depende do Search Console. A multa de sinal vermelho continua dependendo de uma interface adicional no simulador.

# 2.0.1 — 2026-10-07

- Menu gráfico nativo para configurar, ativar e coletar logs.
- Perfil e nome do jogador persistem nas atualizações; o administrador exporta o perfil com o HTTPS verificado da sessão.
- Compatibilidade baseada em recursos do executável e no protocolo multiplayer, com verificações das versões oficiais 0.2.0 e 0.2.11.
- Correção de horários operacionais: 01:40 e 25:40 selecionam a mesma partida com offset lógico zero. Nenhum timetable instalado é alterado.
- Chamadas duplicadas da mesma viagem são ignoradas; transição para outro Schicht ID preserva a avaliação concluída.
- Tutorial simples e limitações documentadas. Testes reais de 0.2.11, Próxima viagem e dois jogadores continuam necessários; a API atual não permite reproduzir a multa específica por sinal vermelho.

# Changelog

## 2.1.9.3 — 15 October 2026

- Adds Start the bus automatically in Setup (PT/EN/DE), enabled by default and independent of company multiplayer. Uncheck it for manual startup and initial IBIS preparation; the BCS timetable remains loaded.
- The native PeDePe adapter now honors the saved autostart preference, including explicitly requested auto-start in vendor arguments. Keeps probes/server arguments, fuel/damage, positioning, trip identity and native/company multiplayer choices intact. The legacy launch uses the same saved preference.
- Retains the choice across language changes, package moves and cumulative upgrades. Includes all 2.1.9.2 directory-recovery, destination and BCS 5.0.3.0 changes.
- Full release notes: `docs/releases/v2.1.9.3.md`.

## 2.1.9.2 — 15 October 2026

- Discovery/profile requests and cold-server polling recover from temporary network failures and HTTP 408/429/500/502/503/504 for up to 30 seconds per request, within the existing startup deadline. Cancellation, offline/disabled/error states and permanent failures remain immediate.
- Retains the real network reason without including the invitation URL; directory errors are translated PT/EN/DE in the adapter, Setup and host panel.
- Preserves published-address/identity checks and all 2.1.9.1 destination, BCS 5.0.3.0 and cumulative recovery changes. HostAgent displays the actual Bridge version.
- Full release notes: `docs/releases/v2.1.9.2.md`.

## 2.1.9.1 — 15 October 2026

- Verify the next-trip destination from the actual HOF index, with bounded correction of a unique destination while stopped and PT/EN/DE feedback. Keep BCS recording active when the destination cannot be verified; never label that warning as confirmed.
- Preserve the 2.1.9 recovery hotfix and support cumulative seven-program upgrades from older/incomplete 2.1 installations, rebuilding the runtime inventory while retaining company, invitation, settings and server files.
- Support the inspected BCS 5.0.3.0 JAR and its renamed next-trip observer owner; retain previous validated builds. Respect BCS-native hosting/joining without injecting a company join over it.
- Full release notes: `docs/releases/v2.1.9.1.md`.

## 2.0.2-dev.4

- Native Host Agent panel with map discovery, JSON import, bulk fleets and independent per-map server settings.
- Demand-driven dedicated servers with duplicate-request reuse and configurable idle shutdown.
- Stable online profile discovery and automatic publication of verified replacement tunnel addresses.
- Optional Windows-login startup, authenticated local agent controls, and PT/EN/DE interface checks.
- Preserves permissive multiplayer and legacy manual profiles; includes the directory service and `docs/AUTO_HOST.md`.

## 2.0.0-dev.5

- Fixed exact trip matching after midnight when BCS displays 00:20 and the map records 24:20. A unique route-compatible overnight departure is required; duplicate civil hours and unknown offsets still fail safely.
- Aligns only the selected overnight record in a temporary timetable ZIP, preserving its ordinal, other departures and the installed map bytes. Company date and world clock are unchanged.
- Added regression coverage for the reported 64-trip Carrão duty, opposite directions, duplicate departures and explicit extended hours.

## 2.0.0-dev.4

- Added administrator-only refresh of existing local company-profile hashes in Setup 9 → 2, preserving company/session/link/clock settings and the declared inventory, with an exact previous-JSON backup.
- Changed asset diagnostics to report changed content rather than claiming a known addon version difference. Player preflight still rejects unapproved script, calendar and other asset changes.
- Company-clock sessions now distinguish a dedicated gateway with no active world from a live clock mismatch; players are told to wait for CompanyHost synchronization. Fixed-date player-hosted rooms remain compatible.
- Added regression checks for the reported calendar/script drift, metadata and backup preservation, cancelled/concurrent updates, undeclared or missing files, and map loading status.

## 2.0.0-dev.3

- Fixed official OpenOMSI 0.2.0 server rejection: its HTTP status reports workspace version 0.1.0. Both the host supervisor and joining bridge now recognize the exact pinned 538ad31 release build with protocol 6.
- Unknown legacy builds, other protocols and OpenOMSI 0.2.9 remain unsupported. Diagnostics now include the actual reported version/protocol.

## 2.0.0-dev.2

- Added an explicit company reference timezone and BCS time shift, with portable timezone data and automatic company calendar selection.
- Added CompanyHost.exe to launch an independently installed OpenOMSI 0.2.0 server with the company clock and maintain it through local administrative clock corrections.
- Live sessions validate the shared company clock independently of each player's departure. Fixed-date profiles and manual historical choices remain supported.
- Setup explains/retries invalid company IDs and supports `company` dates with one-time BCS shift configuration.
- Real multiplayer rendering, boarding and BCS evaluation remain pending user testing.

## 2.0.0-dev.1 — development

- Optional company profiles loaded from a local JSON file or administrator HTTPS URL.
- Automatic selection of a compatible registered session when starting a BBS trip.
- Required asset hashes and full-folder inventories, with administrator-provided download links for missing or different bus/map/repaint packages.
- Server map, clock, capacity, version/protocol and declared-fleet checks; joined-world date/time confirmation before BBS readiness.
- Setup options 8 and 9 for player configuration and company-profile creation.
- Multiplayer disabled by default; CI artifacts only while real two-player BBS validation is pending.

This file distinguishes the imported software version from subsequent repository preparation. Earlier full runtime ZIPs are not represented as cleared GitHub releases.

## v1.1.3 — 2026-10-06

- Published the complete runtime ZIP and checksum as an experimental GitHub prerelease, with fixed download links in English and Portuguese. Publication verifies that all four executable hashes match the live-tested package.
- Recorded the completed Carrão City line 2201 / tour 02 live trip: timetable alignment, real bbs.dll startup, six stops, eight tickets, evaluation transfer and normal openOMSI shutdown.

- Replaced the excluded historical helper with an attributed MIT Go Windows x86 host implementing the pinned openOMSI protocol/ABI and documented BCS-specific startup environment.
- Bundled the helper automatically; users need no extra helper download. Added recognised-copy updates with rollback and exact-byte removal while preserving unknown files.
- Added protocol, lifecycle, idle-message-pump and native Windows stdcall mock-DLL tests, plus complete package integrity/staging tests.
- Builds now produce all four executables, the complete ZIP, tutorial in three languages, source, notices, inventory and checksums.
- Updated runtime/log filenames to v1.1.3 and added downloadable CI build artifacts. Original products/assets remain excluded.
- Automated validation is distinct from live BCS panel, game-trip and online evaluation checks; no vendor authorisation is claimed.

## Repository preparation — 2026-10-06

- Imported the v1.1.2 Go implementation without changing its runtime Go files.
- Added English and Brazilian Portuguese project documentation, MIT licensing for original bridge material, upstream notices and individual acknowledgements.
- Documented the `bbs.odr` write, the Registry launch redirect, bridge-owned runtime files and the limits of integration testing.
- Excluded the old prebuilt native helper, all prebuilt executables, the BCS interface screenshot and real diagnostic/game data.
- Replaced driver/session fixtures with freshly authored synthetic examples and updated the corresponding expected test values.
- Removed the test suite's dependency on a bundled native helper: general checks use a synthetic PE header, while exact historical-hash removal is an explicitly optional local test.
- Added repeatable portable tests, vetting, Windows cross-compilation and facade layout checks, plus a Linux/Windows CI workflow.
- No complete installable GitHub release is supplied by this import.

## v1.1.2 — imported package, 2026-10-06

- Added German setup messages and acceptance of `J`/`Ja` confirmations.
- Clarified that BCS/BBS's "Start OMSI faster" setting must remain unchecked.
- Highlighted the reported unresolved Berlin-Spandau loading issue under openOMSI 0.2.0.
- Kept the route matching, timetable-source checks, diagnostics and compatibility logic from the preceding implementation.
- Included the existing Discord support contact in setup messages.

## Earlier implementation context

v1.1.1 prioritised the physical final stop over the displayed terminus during route matching and expanded local timetable diagnostics. v1.1.0 reorganised setup, rejected ambiguous departure/source selection and refined the compatibility startup lifecycle. These summaries describe historical implementation intent; they do not constitute new live validation of those packages or universal map support.
