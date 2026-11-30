# Veritas

Ferramenta local, multi-perfil, que procura vagas e projetos, gera CVs e cartas **em inglês** adaptados a cada vaga **sem inventar nada**, e acompanha candidaturas e clientes. Corre só na sua máquina (`localhost`), sem conta, sem servidor externo e sem custos além das chaves de IA gratuitas que escolher.

- **Go puro**, sem dependências externas. Um único binário, com a interface HTML embutida.
- **Dados em ficheiros JSON**, uma pasta por perfil. Contactos e chaves ficam **encriptados** (AES-256-GCM).
- **Dev Container** com Go, Chromium (para os PDFs) e poppler (para ler PDFs).

---

## 1. Arrancar

### Opção A — VS Code + Dev Container (recomendado)
1. Instale o **Docker Desktop** (ou Rancher Desktop/Podman) e o **VS Code** com a extensão **Dev Containers**.
2. Abra esta pasta no VS Code e escolha **"Reopen in Container"**.
3. O Veritas compila e arranca sozinho. O browser abre em **http://localhost:8080** (o log fica em `data/veritas.log`).

### Opção B — só Docker
```bash
docker compose up --build
```
Depois, abra http://localhost:8080. A porta só fica acessível a partir desta máquina.

Para usar o **Ollama local**:
1. Arranque com `docker compose --profile ollama up --build`.
2. Descarregue um modelo: `docker compose exec ollama ollama pull qwen2.5:7b`.
3. Em Configurações → IA → Ollama, ative-o e mude a URL base para `http://ollama:11434/v1`.

### Opção C — com Go instalado
```bash
go run .        # http://localhost:8080
```
Sem Chromium, os PDFs não são gerados. Pode abrir o HTML e usar *Imprimir → Guardar como PDF*.

> **Codespaces:** também funciona (deteta o domínio automaticamente). Mas deixa de ser localhost, e o login do Gmail com cliente "Desktop" não funciona lá.

---

## 2. Primeira configuração (10 minutos)

| O quê | Onde obter | Onde colar |
|---|---|---|
| **IA (obrigatório)** — Google Gemini, tier gratuito | aistudio.google.com → *Get API key* | Configurações → IA → Gemini |
| Reserva grátis (opcional) | openrouter.ai, console.mistral.ai | Configurações → IA |
| Claude (opcional, pago por uso) | console.anthropic.com | Configurações → IA |
| **Adzuna** (NL, BE, DE, UK, EUA, BR…) | developer.adzuna.com | Configurações → Fontes |
| **Jooble** (Angola, Portugal, Golfo…) | jooble.org/api/about | Configurações → Fontes |
| Pesquisa web para o analista de mercado (opcional) | Brave Search API ou Tavily | Configurações → Pesquisa |

Use **"Testar ligação"** em cada fornecedor de IA. Os nomes dos modelos mudam com o tempo e podem ser editados; para o Gemini, o padrão é o alias `gemini-flash-latest`.

### Gmail (envio e alertas)
Use uma **conta Gmail dedicada** às candidaturas.

1. Em console.cloud.google.com, crie um projeto e ative a **Gmail API**.
2. Configure o **ecrã de consentimento OAuth** como *External*, em modo de teste. Adicione o email dedicado como **utilizador de teste**.
3. Em **Credenciais**, crie um *ID de cliente OAuth* do tipo **"App para computador" (Desktop)**.
4. Cole o *Client ID* e o *Client secret* em Configurações → Email.
5. Em cada perfil, vá a **Contactos & cofre → Ligar Gmail**.

### Alertas de vagas por email (LinkedIn, Indeed, Bayt, GulfTalent, Net-Empregos, Malt, Upwork…)
Estes portais proíbem automação. A forma legítima é usar os alertas por email que eles próprios enviam:

1. Crie alertas nesses portais com o email dedicado.
2. No Gmail, crie um filtro que aplique a etiqueta **`job-alerts`** a esses emails.
3. Em Preferências → Fontes, ative **"Alertas por email"**.

O agente lê só essa etiqueta e extrai as vagas.

---

## 3. Como se usa

1. **Criar perfil.** Preencha os contactos dedicados (ficam no cofre) e suba o CV em qualquer formato e idioma: HTML, PDF, DOCX, ODT, TXT ou MD. Pode subir vários ficheiros.
2. **Entrevista.** A IA pergunta o que falta: números reais, liderança, períodos sem registo, estado dos projetos. Frases do CV que as datas contradizem (ex.: "over 10 years" quando as experiências somam cerca de 8) ficam **"sem evidência"** até as confirmar.
3. **Revisão.** Confirme o perfil mestre. É a única fonte de verdade.
4. **Preferências.** Defina:
   - palavras-chave e grupos de países (NL · AO · PT · BR · Benelux/DE/UK/EUA · Golfo · Global);
   - autorização de trabalho por país e salários mínimos;
   - tipos de trabalho, incluindo temporário, part-time, gigs e o **modo férias**;
   - fontes, empresas-alvo (Greenhouse/Lever/Ashby/Recruitee) e feeds RSS.
5. **Vagas.** Use **Procurar agora**, ou a procura diária automática. Cada grupo mostra até N vagas acima do limiar, sem encher a lista com vagas fracas. A pontuação é explicada (stack, salário, remoto, país, tipo de empresa) e mostra as etiquetas de compatibilidade e o líquido estimado.
6. **Aprovar → gerar.**
   - **Modo automático:** gera logo, com o sistema a escolher template, tom e carta.
   - **Modo misto:** as escolhas vêm pré-preenchidas num ecrã e você ajusta.
   - **Modo guiado:** passo a passo.

   Sai sempre uma versão de design **e** uma versão **ATS**.
7. **Rever.** Cada frase mostra os fatos que cita (↳ IDs) e o estado: verificada, corrigida, removida ou por rever.
   - Pode editar à vontade.
   - Texto seu sem fato de suporte fica marcado e **bloqueia o envio** até o confirmar ("é verdade → adicionar ao perfil") ou remover.
8. **Enviar.**
   - **Por email (Gmail):** com confirmação e um limite diário.
   - **Por portal:** abre o link e você submete o CV ATS ou o texto para formulários.

   Depois, o **tracker** acompanha o estado e cria os lembretes de follow-up.

### Modo Negócio (ZZP / autónomo)
- **Portfólio.** Adicione sites, ZIPs ou pastas de código, ou texto. O código é analisado como evidência:
  - `.env` e chaves são ignorados, e segredos são removidos **antes** de qualquer envio;
  - projetos de cliente sob NDA podem ser marcados como confidenciais e nunca saem da máquina.
- **Case studies, estratégia** (nicho, cliente ideal, 3 pacotes), **meta** (ex.: €30k, €5k/mês por projeto) com a matemática do pipeline, e **CRM** em kanban.
- **Propostas** com 3 opções de preço, verificadas contra os fatos. Há também a **preparação de calls**, o **treino com o coach** (role-play de cliente cético e feedback) e a **reunião semanal** às segundas.

### Fiscal
- Indique a sua situação: residência, empregado e/ou autónomo, registos (ZZP/KVK, recibos verdes, MEI…) e cláusulas do contrato.
- O sistema mostra a compatibilidade em cada vaga (B2B, EOR, W-8BEN, falso freelance, cláusula de trabalho paralelo) e o líquido estimado **com a taxa efetiva que você indicar**.
- Gera uma **ficha de enquadramento** a partir da base de regras versionada (NL, PT, BR; AO mínima). Os ficheiros estão em `internal/rules/fiscal/`, e as cópias locais atualizadas ficam em `data/rules/fiscal/`.
- **É orientação, não aconselhamento.** Confirme sempre com um contabilista.

---

## 4. Privacidade e segurança
- O servidor só aceita pedidos para `localhost`, bloqueando *DNS rebinding*. Os POST de outras origens são recusados, o que impede páginas maliciosas de enviar emails por si.
- **Os modelos de IA nunca recebem** nome, email, telefone, morada ou números fiscais. Antes da extração, o texto do CV é limpo, e os contactos só são juntados no momento de gerar o PDF.
- Texto de vagas, emails e sites é tratado como **dados não confiáveis**, com proteção contra *prompt injection*. Endereços de email tirados de anúncios são assinalados para confirmação.
- Há um PIN opcional por perfil (PBKDF2). Sem PIN, quem usa a máquina pode abrir o perfil. Com PIN, não há recuperação se o esquecer.
- Retenção automática: as vagas rejeitadas e os rascunhos não enviados são apagados após N dias.
- Idade apenas como número, nunca a data de nascimento. Nos EUA, a idade e a foto são sempre omitidas.

## 5. Onde ficam os dados
```
data/
├── index.json · global.json · secrets.enc/.key    ← perfis, configurações, chaves (encriptadas)
├── cache/                                         ← respostas das APIs de vagas (6 h)
└── profiles/<perfil>/
    ├── profile.json  versions/                    ← perfil mestre + histórico
    ├── vault.enc  (vault.key ou vault.salt)        ← contactos, token Gmail
    ├── jobs.json  applications.json  business.json  fiscal.json  interview.json
    └── output/<candidatura>/                       ← CV, CV-ATS e carta (HTML, PDF, TXT)
```
- **Backup:** copiar `data/`.
- **Apagar um perfil:** botão em "Contactos & cofre", que remove a pasta inteira.

## 6. Limitações honestas
- As APIs públicas de vagas mudam de formato e de regras. Se uma fonte deixar de trazer resultados, o relatório da procura mostra o erro e as outras continuam a funcionar.
- O mercado de Angola tem poucas fontes com API: conte sobretudo com os alertas por email e o Jooble.
- Os tiers gratuitos de IA têm limites diários. O sistema pré-filtra sem IA e limita as análises por procura (configurável), e muda automaticamente para o fornecedor seguinte se um falhar.
- A procura diária só corre enquanto o contentor está ligado.

## 7. Código
```
main.go                    arranque, flags, agendador
internal/store             ficheiros JSON por perfil, modelos
internal/profile           perfil mestre, fatos com IDs, anos calculados
internal/vault             cofre AES-GCM, PIN
internal/llm               Gemini/OpenRouter/Mistral/Ollama (OpenAI-compat) + Anthropic, fallback
internal/textx             HTML/PDF/DOCX/ODT → texto, redação de dados pessoais, scanner de segredos
internal/collect           Remotive, Arbeitnow, RemoteOK, Himalayas, WWR, Adzuna, Jooble, Gupy, Greenhouse, Lever, Ashby, Recruitee, RSS
internal/agents            extração, entrevista, análise, scoring, redator, verificador, ATS, carta, fiscal, negócio
internal/render            templates Modern Minimal · Hybrid Sidebar · Impact-First · carta; PDF via Chromium
internal/gmail             OAuth, envio, leitura de alertas
internal/web               interface (HTML + CSS + JS mínimo)
internal/rules/fiscal      base de regras fiscais versionada
```
Testes: `go test ./...`. Incluem um fluxo completo com IA simulada (o CV real como entrada), o verificador a apanhar números e competências inventadas, a confirmação de que os dados pessoais não chegam à IA, os coletores com respostas no formato real das APIs e todas as páginas da interface.
