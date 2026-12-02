# Commandes et interface web

La CLI et le web appellent la même couche (`app.Service`). Toute action web a sa commande, toute commande d'action a sa route et son bouton : un test échoue si une route n'a pas d'action, une action pas de commande, ou une action pas de bouton.

## Commandes

Syntaxe : `necromanciarr <command> [arguments] [options]`. Les arguments positionnels viennent **avant** les options. Options de valeur : `--name value` ou `--name=value`. Une option ne se reconnaît que sous ces formes, `--name` pour une option booléenne : un mot nu ou à un seul tiret (`yes`, `-json`) est refusé avec le code de sortie 2. Toute option que la commande ne connaît pas est transmise à la configuration (`--config-dir`, `--db-path`, `--listen`, `--language`, `--library-api`, `--read-bytes-per-second`, `--cross-seed-config`, `--cross-seed-mode`, `--verify-mode`), qui refuse ce qu'elle ne connaît pas.

| Commande | Effet | Options |
|---|---|---|
| `scan`, `match`, `verify`, `link`, `seed` | lance une étape ([01-pipeline.md](01-pipeline.md)) | `verify` seulement : `--mode fast` ou `--mode full` pour ce lancement, sinon le réglage `verifyMode` ; autre valeur ou option répétée : code de sortie 2 |
| `status` | candidats par état, propositions par décision, étapes d'application, mode cross-seed effectif, torrents vérifiés non proposés (`held`, une ligne `held:` par torrent avec la raison) | |
| `proposals list` | liste les propositions | `--kind K`, `--state S`, `--group G`, `--source S`, `--current-only` |
| `proposals accept <id>` | accepte une proposition de torrent | `--allow-partial-pack` |
| `proposals accept-group <groupe>` | accepte la principale du groupe (et les `cross_seed` en mode `native`) | |
| `proposals reject <id>` | rejette (depuis `pending` seulement) | |
| `proposals choose <id>` | fait d'une proposition `full` la principale de son groupe | |
| `proposals force <id>` | démarre un `partial_annex` en pause ([03-seed-safety.md](03-seed-safety.md)) | `--yes` obligatoire |
| `dedupe plan` | propose des liens pour les copies côté torrent | |
| `dedupe apply <id>` ou `--all-accepted` | accepte (si en attente) et applique une proposition ; ou applique, une à une, toutes les acceptées | `--dry-run`, `--all-accepted` |
| `repair scan` | propose la nouvelle cible des liens cassés | `--dir D` |
| `repair apply <id>` ou `--all-accepted` | idem `dedupe apply` | `--dry-run`, `--all-accepted` |
| `links list` | liste les liens enregistrés avec leur état courant, en lecture seule | `--state S`, `--limit N`, `--offset N` |
| `doctor` | diagnostic ([02-configuration.md](02-configuration.md)) | `--check ID` (répétable) |
| `sources list` | la chaîne de sources dans son ordre, sans requête réseau | |
| `sources test <name>` | teste un indexeur : `t=caps` et une recherche vide, au quota du jour | |
| `volumes list` | le disque local, chaque volume local nommé et chaque volume sftp : adresse, état, dernière sonde, sans connexion | |
| `volumes probe <name>` | sonde à nouveau un volume local nommé ou sftp dans son premier dossier de liens | |
| `volumes commands <name>` | les lignes `ssh exec` exactes que la garde distante doit admettre | |
| `sftp trust <name>` | affiche l'empreinte de la clé d'hôte ; l'ajoute à `knownHosts` sur `--yes` (CLI seulement) | `--yes` |
| `account status` | état du compte opérateur : existence, identifiant, clés de sécurité par sorte, TOTP (CLI seulement) | `--json` |
| `account reset` | efface le compte, ses clés, son TOTP et ses sessions (CLI seulement) | `--yes`, `--json` |
| `serve` | sert l'interface et l'API jusqu'à SIGINT ou SIGTERM | |
| `healthcheck` | sonde `/healthz` sur la boucle locale | |
| `api-key` | affiche un jeton aléatoire neuf ; `--secret` : une clé de scellement | |
| `config check` | affiche la configuration effective, secrets masqués, avec l'origine de chaque valeur ([02-configuration.md](02-configuration.md)) | |
| `config get [key]` | la vue de configuration entière, ou un seul réglage ou une seule liste | |
| `config set <key> <json>` | enregistre un réglage (valeur JSON : `'"symlink"'`, `'["provider"]'`) | `--value-stdin` |
| `config unset <key>` | retire le réglage de la base (retour à cross-seed ou au défaut) | |
| `config item set <list> <item-id> <json>` | enregistre un élément de liste : surcharge d'un élément de cross-seed ou ajout | `--element-stdin` |
| `config item delete <list> <item-id>` | masque un élément de cross-seed, ou supprime un ajout | |
| `config item unset <list> <item-id>` | retire la surcharge : l'élément de cross-seed revient | |

Valeurs : `--kind` parmi `full partial_annex partial_pack cross_seed conflict dedupe repair` ; `--state` d'une proposition parmi `pending accepted rejected applied failed superseded` ; `--state` d'un lien parmi `ok diverged lost unreadable` ; `--limit` vaut 200 par défaut et 1000 au plus, `--offset` part de 0 ; `--source` vaut `provider` ou `torznab:<name>`. Une valeur inconnue est un défaut d'usage (exit 2), jamais une liste vide.

Chaque proposition porte `details.source`, la source qui a fourni son candidat (`provider` ou `torznab:<name>`, jamais une URL) ; `--source` (paramètre `source` du web) ne garde que les propositions de cette source.

`sources list` rend une ligne par source dans l'ordre de la chaîne (`sourceOrder`, le fournisseur toujours premier), puis les indexeurs configurés hors de `sourceOrder` (`order` 0) : `order`, `source`, `type` (`provider` ou `torznab`), `tracker` (le `torznab[].tracker` déclaré ; une valeur en forme d'URL n'est rendue que `scheme://host/***`), `state`, `queries` et `downloads` (`{"used", "cap"}` : usage sur 24 h glissantes face à `maxQueriesPerDay` et `maxDownloadsPerDay` ; `null` pour le fournisseur, sans quota), `caps_cached` (vrai quand les capacités de l'indexeur sont dans le cache de 24 h du client de ce processus ; faux sinon, ou tant qu'une requête `t=caps` est en cours) et `last_error`. `state` vaut `ok`, `blocked` (un `Retry-After` reçu écarte l'indexeur), `exhausted` (un plafond du jour est atteint) ou `disabled` (hors de la chaîne : sans `libraryApi`, ou absent de `sourceOrder`). `last_error` est le code de la dernière requête en échec de l'indexeur, vide après une réussite : `indexer_unavailable` (injoignable, délai dépassé, statut d'erreur), `indexer_access_denied`, `indexer_hostile_response` (réponse hostile ou illisible), `indexer_budget_exhausted`, `foreign_download_host` ; jamais le texte de l'erreur ni une URL. `indexer_budget_exhausted` y vient aussi du plafond par exécution atteint pendant la dernière exécution. La CLI affiche le libellé traduit entre parenthèses. L'état `blocked` et `last_error` vivent dans le processus qui a fait les requêtes (le serveur pour l'interface) ; une commande CLI, processus neuf, ne voit que l'usage et les plafonds, lus en base.

`sources test <name>` accepte `torznab:<name>` ou le seul nom de l'indexeur. Il passe par le budget comme Match : chaque requête est comptée au quota du jour, un indexeur écarté ou à son plafond n'est pas joint. Des capacités encore en cache dans le processus (24 h) ne sont pas redemandées. L'intervalle `minInterval` ne tient que dans un processus : un test lancé par la CLI a son propre client, qui ne voit pas les requêtes du serveur ; les plafonds du jour, eux, restent atomiques entre processus. Un second test du même indexeur pendant qu'un premier tourne dans le même processus est refusé (`refused`). Résultat : `{"source", "result": "ok"|"failed", "error"}`, `error` portant un des codes de `last_error` ; un échec du test sort en code 1. Le fournisseur ne se teste pas ici (`refused`, voir `doctor --check library-api`), un nom inconnu est un `not_found`, un indexeur hors de la chaîne un `not_configured`.

`volumes list` rend le disque local (`volume` vide, `type` `local`, la CLI l'appelle `local`) puis chaque fournisseur `local` (`address` : ses dossiers séparés par une virgule) et chaque fournisseur `sftp` : `volume`, `type`, `address` (hôte:port seul, jamais le compte, un mot de passe ni le chemin d'une clé), `state` (`ok` : session vivante ; `broken` : session perdue ; `unknown` : jamais joint dans ce processus, ou nouvelle étape commencée), `capabilities` (`symlink`, `hardlink`, `atomic_replace`, `server_copy`, `identity` pour l'identité distante par `stat`, `hashes`, `reasons` : codes d'absence par fonction) et `probed_at`, lus dans la dernière sonde enregistrée ; `null` tant qu'aucune sonde n'a tourné. Aucune connexion n'est ouverte. L'état vit dans le processus : une commande CLI voit `unknown`, le serveur l'état de ses sessions.

`volumes probe <name>` prend le verrou des étapes (`stage_running` pendant une étape), rend la session courante, rouvre le volume et le sonde dans son premier dossier de `linkDirs`, ouvert par le registre (jamais une racine de bibliothèque), puis enregistre le résultat et sa date. Résultat : `{"volume", "result": "ok"|"failed", "error", "capabilities", "probed_at"}` ; `error` est un code stable : `host_key_unknown`, `host_key_mismatch`, `auth_refused`, `known_hosts_unreadable`, `identity_key_too_weak`, `remote_unavailable`, `remote_exec_required`, `link_dir_overlaps_library`, `no_link_dir` (aucun dossier de liens sur ce volume, rien n'est écrit) ou `probe_failed`. Une sonde en échec sort en code 1. Une seconde sonde du même volume pendant qu'une première tourne est refusée (`refused`) ; un nom qui n'est ni un fournisseur `local` ni un fournisseur `sftp` est un `not_found`. Un volume `local` est sondé dans le premier dossier de `linkDirs` posé sous un de ses dossiers : hardlink, symlink et reflink sont mesurés pour de vrai, sans laisser de fichier.

`volumes commands <name>` rend `{"volume", "lines", "guard_script"}` : les lignes exactes, dans l'ordre d'envoi, que [remote-command-guard.sh](remote-command-guard.sh) admet. En JSON, la tabulation de la ligne `stat` est l'échappement `\t` ; la sortie texte écrit les lignes seules sur stdout, octet pour octet, tabulations comprises (`necromanciarr volumes commands seedbox > lines.txt`), et l'indication du script sur stderr.

`sftp trust <name>` est une commande de la CLI seule : aucune route web, aucune action du registre. Ajouter une clé de confiance depuis un navigateur, sur une empreinte vue à distance, serait un piège à hameçonnage. Elle ne lance aucun serveur et ne lit la base qu'en lecture seule, pour la configuration. Elle joint l'adresse du fournisseur, lit la clé d'hôte pendant l'échange de clés puis coupe avant toute authentification : aucune méthode n'est essayée, aucun secret n'est lu ni envoyé. Elle affiche « Empreinte de la clé d'hôte de seedbox : SHA256:… » et rappelle de vérifier cette empreinte par un autre canal (console de l'hébergeur, `ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub` sur le serveur).

- Sans `--yes` : rien n'est écrit, sortie en code 2.
- Avec `--yes` : la ligne `known_hosts` (forme `[host]:port` hors port 22, non hachée) est ajoutée en fin de `knownHosts`, sans jamais tronquer le fichier ; « Ajoutée à /data/ssh/known_hosts. ». Un fichier absent est créé en `0600` ; son dossier doit exister. Un lien symbolique, un fichier spécial ou un dossier absent donnent `known_hosts_not_writable`.
- Clé déjà épinglée pour l'hôte : « Clé déjà approuvée », rien n'est écrit, code 0.
- Autre clé épinglée pour l'hôte : `host_key_mismatch`, code 1 ; rien n'est remplacé ni ajouté, corriger le fichier soi-même après vérification.
- Fournisseur inconnu ou d'un autre type : code 1. Serveur injoignable : `remote_unavailable`, code 1.

`account status` affiche si un compte existe, son identifiant, le nombre de clés de second facteur et de clés d'accès (`passkey`) et la présence du TOTP ; jamais d'empreinte de mot de passe, de secret ni de jeton. `account reset` supprime en une transaction le compte, ses clés, son TOTP et toutes les sessions : sans `--yes` il ne supprime rien et sort avec le code 2. Les deux commandes sont de la CLI seule, travaillent sur la base sans serveur (ou pendant qu'il tourne : il voit le changement aussitôt), tolèrent une configuration stockée invalide et n'amorcent aucun secret. Après `account reset`, le jeton du premier lancement (`NECROMANCIARR_AUTH_TOKEN`, dans le `.env` du dossier de configuration) rouvre l'écran de création du compte : c'est le recours si l'accès web est perdu, et c'est l'accès à la machine qui le garantit.

`config get`, `config set|unset` et `config item set|delete|unset` passent par la même couche que la page Configuration et les routes `/api/config`. Une écriture est validée par le chargeur sur une copie de la base avant d'être faite : une valeur refusée n'écrit rien (code 2, le message nomme la clé ou l'élément, jamais une valeur). Les secrets sont scellés à l'écriture et rendus `null` par `config get` ([02-configuration.md](02-configuration.md#secrets-scellés)). Un secret passé en argument reste dans l'historique du shell : `--value-stdin` et `--element-stdin` lisent la valeur sur l'entrée standard (1 Mio au plus, espaces de bord retirés) ; donner la valeur en argument et sur stdin, ou ni l'un ni l'autre, est un défaut d'usage. Une écriture réussie répond `{"action", "restartRequired": true}` : la CLI n'avertit pas un `serve` déjà lancé, qui doit être relancé (seule l'interface déclenche le rechargement). Sans `NECROMANCIARR_SECRET_KEY`, écrire un secret sort en code 1 (`secret_key_missing`). Une clé ou une liste inconnue est un défaut d'usage (exit 2).

`dedupe apply <id>` et `repair apply <id>` exigent la bonne nature (`wrong proposal kind`) et une proposition applicable (`ambiguous` et `lost` ne le sont pas). Sans `--dry-run`, une proposition en attente est acceptée puis appliquée ; avec `--dry-run`, tous les contrôles tournent sans rien créer. `--all-accepted` n'applique que les propositions déjà acceptées de la nature, continue après un échec et se combine avec `--dry-run`.

### Codes de sortie

| Code | Sens |
|---|---|
| 0 | réussi ; les avertissements sont une ligne `warning: …` par avertissement sur stderr (une étape qui a des éléments en échec sort 0 avec `N item(s) failed`) |
| 1 | échec : étape déjà en cours, composant non configuré, examen des liens en cours, erreur d'entrée-sortie, au moins un `fail` de `doctor`, `healthcheck` indisponible |
| 2 | usage : commande, option ou identifiant invalide, ou confirmation manquante (`proposals force` sans `--yes`) |
| 3 | proposition périmée (`stale_proposal`) |
| 4 | action refusée par une règle (litige, pack partiel sans option, proposition non acceptée, hors racines, client en lecture seule…) |

Avec `--all-accepted` : 3 si une proposition était périmée, sinon 1 si une a échoué.

### Sortie `--json`

`--json` est accepté par toutes les commandes d'action et de lecture (pas par `serve`, `healthcheck`, `api-key`, `config check` qui a sa sortie JSON propre). stdout porte le JSON indenté, trié par clé, secrets masqués ; les avertissements y figurent déjà et ne sont pas répétés sur stderr. Les listes vides sont `[]`, jamais `null`. Une erreur est `{"error": {"code": "...", "message": "..."}}` sur stdout, avec le même code de sortie. Les champs sont en `snake_case`.

`proposals accept|reject|choose` répondent `{"proposal_id", "action"}` ; `accept-group` `{"group_id", "accepted": [...]}` ; `dedupe apply` et `repair apply` un objet `{proposal_id, applied, dry_run, link_target, bytes_read, warnings}`, ou un tableau de ces objets (avec `error` par élément en échec) pour `--all-accepted`.

### `serve`, `healthcheck`, `api-key`

- `serve` écrit la ligne de journal `server_listening` (`listening on http://<address>`, traduite) sur stdout et, hors boucle locale, la ligne `non_loopback_warning` (`listening outside loopback, every api request needs the bearer token`, traduite) sur stderr. Au premier démarrage, `serve` génère d'abord `NECROMANCIARR_SECRET_KEY` et `NECROMANCIARR_AUTH_TOKEN` absents dans le `.env` du dossier de configuration (voir [02](02-configuration.md#amorçage-au-premier-démarrage)) ; si le `.env` ne peut pas être écrit, il sort en code 1, même en boucle locale, avec le message traduit « impossible d'écrire le .env dans … », avant d'ouvrir la base. Une fois les deux secrets présents, hors boucle locale sans `NECROMANCIARR_AUTH_TOKEN` valide, la validation refuse : `listen "0.0.0.0:8787" is not loopback: set NECROMANCIARR_AUTH_TOKEN (at least 32 characters, generate one with necromanciarr api-key)`. Les autres commandes, `healthcheck` compris, chargent la même configuration sans jeton. Arrêt propre à SIGINT/SIGTERM : requêtes en cours terminées sous 10 s, jobs annulés.
- `healthcheck` charge la même configuration, interroge `GET /healthz` sur l'hôte d'écoute (`0.0.0.0`, `::` ou hôte vide sont sondés par `127.0.0.1`), 3 s au plus, sans proxy ni redirection. Il affiche `ok` (exit 0, identique dans les deux langues) ou la ligne `healthcheck_failed` (`healthcheck: unavailable`, traduite, exit 1) et rien d'autre.
- `api-key` tire 256 bits d'aléa, les affiche en base64url sans remplissage (43 caractères) sur stdout et rappelle sur stderr de les mettre dans `.env`. Rien n'est écrit sur disque ni journalisé. `api-key --secret` fait de même pour `NECROMANCIARR_SECRET_KEY` (32 octets, voir [03](03-seed-safety.md#passkeys-des-torrent-dindexeur)).

## Serveur web

### Authentification

Sans compte, l'API s'ouvre par un jeton `Bearer` ; avec un compte, par un cookie de session seul (voir [02](02-configuration.md#compte-et-authentification) et [Compte et session](#compte-et-session-apiauth)). Les lignes ci-dessous décrivent le jeton, qui sert aussi à créer le compte. `NECROMANCIARR_AUTH_TOKEN` (32 caractères au moins) est la seule source du jeton : `serve` en génère un dans le `.env` au premier démarrage s'il manque (affiché une fois sur stderr) ; `necromanciarr api-key` en tire un à définir soi-même.

| Écoute | Jeton | Contrôle de `Host` |
|---|---|---|
| boucle locale (`127.0.0.1`, `[::1]`, `localhost`) | facultatif ; sans jeton, l'API est ouverte à tout processus local | oui |
| autre adresse (`0.0.0.0`, IP du réseau) | **obligatoire** au démarrage de `serve` (pas pour les commandes ponctuelles) | non : le jeton protège quel que soit le nom, derrière un mandataire notamment |

- Le jeton ne se lit que dans `Authorization: Bearer <token>` (schéma insensible à la casse), jamais dans l'URL ni un cookie. Comparaison des empreintes SHA-256 en temps constant. Un jeton refusé : 401, `WWW-Authenticate: Bearer`, une ligne de journal `api: unauthorized request from <address>`, sans limite de débit.
- Un jeton défini sur une écoute en boucle locale est exigé aussi.
- Dès qu'un compte existe, le jeton est refusé partout (401 `bearer_disabled`) ; `account reset` le rouvre sans redémarrage.
- `Host` doit être l'adresse d'écoute, `localhost`, `127.0.0.1` ou `[::1]` sur le même port, ou l'hôte de `publicUrl` quand elle est posée (anti DNS rebinding) ; sinon 403 `unknown host header`.
- `Sec-Fetch-Site: cross-site` : 403 `cross-site request refused`, toutes méthodes.
- `POST`, `PUT`, `PATCH`, `DELETE` : `Content-Type: application/json` obligatoire, même sans corps (415 sinon) ; si `Origin` est présent il doit être celui de la requête, ou `publicUrl` quand elle est posée (403 sinon) ; sans `Origin` et sans authentification par le jeton `Bearer`, `X-Requested-With: necromanciarr` est exigé. Corps de 64 Kio au plus (413), JSON strict : champ inconnu ou texte après l'objet donne 400 `invalid json body` ; un corps vide vaut un objet vide.
- Aucun en-tête CORS n'est posé. Toute réponse porte `X-Content-Type-Options: nosniff`, `Referrer-Policy: no-referrer`, `X-Frame-Options: DENY`, `Cross-Origin-Opener-Policy: same-origin` et une CSP `default-src 'self'` (ni script, ni style, ni ressource inline ou externe). L'API ajoute `Cache-Control: no-store`.
- `GET /healthz` est public, sans contrôle : `200 ok` ou `503 unavailable` selon la réponse de la base (2 s). Il ne rend ni version ni configuration.
- Délais du serveur : en-têtes 10 s, lecture 30 s, inactivité 120 s, en-têtes de 16 Kio au plus.

### Compte et session (`/api/auth`)

Ces routes portent le compte opérateur (voir [02](02-configuration.md#compte-et-authentification)). Accès : **public** (ni jeton ni session), **jeton** (le jeton `Bearer`, pour créer le compte), **session** (cookie de session). Les corps JSON sont stricts : un champ inconnu donne 400 `usage`.

| Méthode | Chemin | Accès | Corps | Réponse |
|---|---|---|---|---|
| GET | `/api/auth/session` | public | | 200 `{state, webauthnAvailable}` ; `state` vaut `no_account`, `logged_out` ou `authenticated` ; `username` et `secondFactors` (`{keys, passkeys, totp}`) seulement si `authenticated` |
| POST | `/api/auth/setup` | jeton | `{username, password}` | 201 `{state: "authenticated"}` + cookie de session ; 403 `setup_token_required`, 401 `unauthorized`, 409 `account_exists` |
| POST | `/api/auth/login` | public | `{username, password}` | 200 `{state: "authenticated"}` + cookie de session, ou 200 `{state: "second_factor_required", factors, webauthn}` + cookie d'avant session, sans session ; `factors` contient `webauthn` et `totp` |
| POST | `/api/auth/webauthn/login/finish` | public + cookie d'avant session | `{credential}` | 200 `{state: "authenticated"}` + cookie de session |
| POST | `/api/auth/totp/login` | public + cookie d'avant session | `{code}` | idem |
| POST | `/api/auth/passkey/login/begin` | public | `{}` | 200 `{state: "logged_out", webauthn}` + cookie d'avant session |
| POST | `/api/auth/passkey/login/finish` | public + cookie d'avant session | `{credential}` | 200 `{state: "authenticated"}` + cookie de session |
| POST | `/api/auth/logout` | session | `{}` | 200 `{state: "logged_out"}`, cookie effacé |
| POST | `/api/auth/logout-all` | session | `{}` | idem, toutes les sessions révoquées |
| POST | `/api/auth/password` | session | `{currentPassword, newPassword}` | 200 `{}`, les autres sessions sont révoquées |
| GET | `/api/auth/sessions` | session | | 200, tableau `{current, createdAt, lastSeenAt, address}` |
| POST | `/api/auth/webauthn/register/begin` | session | `{password, kind}` ; `kind` vaut `second_factor` ou `passkey` | 200 `{webauthn}` |
| POST | `/api/auth/webauthn/register/finish` | session | `{name, credential}` | 201 `{}` |
| GET | `/api/auth/webauthn/credentials` | session | | 200, tableau `{id, name, kind, createdAt, lastUsedAt}` |
| PATCH | `/api/auth/webauthn/credentials/{id}` | session | `{name}` | 200 `{}` |
| DELETE | `/api/auth/webauthn/credentials/{id}` | session | `{password}` | 200 `{}` |
| POST | `/api/auth/totp/setup/begin` | session | `{password}` | 200 `{otpauthUri, secret, qrPngBase64}` (`qrPngBase64` peut être `null`) |
| POST | `/api/auth/totp/setup/finish` | session | `{code}` | 201 `{}` |
| DELETE | `/api/auth/totp` | session | `{password}` | 200 `{}` |

Une route de session sans session valide répond 401 `session_required`. `credential` est le `toJSON()` du `PublicKeyCredential` renvoyé par le navigateur ; `webauthn` porte les options `{publicKey: …}` à lui passer. Ces routes ne sont pas dans le registre des actions : elles n'ont pas d'équivalent CLI, hormis `account status` et `account reset`.

Codes d'erreur de ces routes (corps `{"error": {"code", "message"}}`) :

| Code | HTTP | Cas |
|---|---|---|
| `bearer_disabled` | 401 | un en-tête `Authorization` alors qu'un compte existe |
| `session_required` | 401 | cookie de session absent, inconnu ou expiré |
| `setup_token_required` | 403 | création du compte sans `NECROMANCIARR_AUTH_TOKEN` configuré |
| `account_exists` | 409 | `setup` alors qu'un compte existe |
| `invalid_username`, `password_too_short`, `password_too_long` | 400 | identifiant hors de 1 à 64 caractères, mot de passe hors de 12 caractères et 128 octets |
| `invalid_credentials` | 401 | identifiant inconnu, mauvais mot de passe (même réponse), ou mot de passe actuel faux |
| `throttled` | 429 | limiteur ; `Retry-After` donne les secondes à attendre |
| `step_expired` | 401 | état d'avant session ou de cérémonie absent, expiré ou déjà utilisé |
| `login_ticket_invalid` | 401 | billet de connexion expiré, déjà utilisé ou lié à un mot de passe changé |
| `invalid_assertion` | 401 | clé refusée (signature, origine, compteur, vérification de l'utilisateur) |
| `invalid_code` | 401 | code TOTP faux ou déjà utilisé |
| `webauthn_unavailable` | 503 | WebAuthn indisponible pour `publicUrl` |
| `totp_unavailable` | 503 | `NECROMANCIARR_SECRET_KEY` absente |
| `totp_secret_unreadable` | 500 | le secret TOTP enregistré ne se descelle plus (clé de scellement changée) |
| `credential_not_found` | 404 | clé inconnue |
| `invalid_credential_name` | 400 | nom de clé vide ou de plus de 64 caractères |
| `usage` | 400 | champ trop long (code de plus de 16 octets, identifiant de clé de plus de 256 octets), `kind` inconnu, corps invalide |

Les cookies sont posés par ces routes seules ; `necromanciarr-session` (`__Host-necromanciarr-session` en https) vit jusqu'à l'échéance de la session, `necromanciarr-preauth` (`__Secure-necromanciarr-preauth` en https) 5 minutes, et seulement sous `/api/auth`. Le jeton de session n'est lu que dans le cookie, jamais dans un en-tête ni dans l'URL.

Pour un client de l'API : seuls 401 `session_required` et 401 `bearer_disabled` disent que la session est perdue et qu'il faut se reconnecter. Tout autre 401 (`invalid_credentials`, `invalid_code`, `invalid_assertion`, `step_expired`, `login_ticket_invalid`) est l'erreur d'un formulaire, pas une déconnexion. Une requête qui n'est pas authentifiée par le jeton `Bearer` (cookie de session, route publique) doit porter `Origin` ou `X-Requested-With: necromanciarr` sur un `POST`, `PUT`, `PATCH` ou `DELETE`.

### Routes

| Méthode | Chemin | Action | Corps / paramètres | Réponse |
|---|---|---|---|---|
| GET | `/api/status` | `status` | | 200 |
| GET | `/api/proposals` | `proposals list` | `decision`, `kind`, `group`, `current_only`, `source` | 200, tableau ; chaque proposition porte `updated_at` (RFC 3339 UTC : le plus récent de sa création, de sa décision et de sa dernière étape d'application ; vide si inconnu) |
| POST | `/api/proposals/{id}/accept` | `proposals accept` | `{"allow_partial_pack": bool}` | 200 |
| POST | `/api/proposals/{id}/reject` | `proposals reject` | | 200 |
| POST | `/api/proposals/{id}/choose` | `proposals choose` | `{"candidate_id": n}` (le candidat de la proposition ou un membre de son litige) | 200 |
| POST | `/api/proposals/{id}/force` | `proposals force` | `{"confirm": true}` | 200 |
| POST | `/api/groups/{id}/accept` | `proposals accept-group` | | 200 |
| POST | `/api/stages/{stage}/run` | `run` | `stage` parmi `scan match verify link seed` ; `?refresh=1` (ou `true`) pour `match` seulement : ignore le cache des recherches du fournisseur et le réécrit, `refresh=1` sur une autre étape, une valeur illisible (autre que `1`, `true`, `0`, `false`, ou clé répétée) ou un paramètre inconnu donne 400 ; `?mode=fast` ou `?mode=full` pour `verify` seulement : mode de ce lancement, sinon le réglage `verifyMode` ; sur une autre étape, une autre valeur ou une clé répétée : 400 | 202, job |
| POST | `/api/dedupe/plan` | `dedupe plan` | | 202, job |
| POST | `/api/dedupe/{id}/apply` | `dedupe apply` | `{"dry_run": bool, "accept_pending": bool}` | 202, job |
| POST | `/api/repair/scan` | `repair scan` | `{"directory": "..."}` | 202, job |
| POST | `/api/repair/{id}/apply` | `repair apply` | `{"dry_run": bool, "accept_pending": bool}` | 202, job |
| GET | `/api/links` | `links list` | `state`, `limit`, `offset` | 200, page |
| POST | `/api/doctor/run` | `doctor` | `{"checks": ["config", …]}` (vide : tous) | 200, rapport |
| POST | `/api/doctor/checks/{checkId}` | `doctor` | `{}` | 200, rapport |
| POST | `/api/setup/test` | | `{"kind": "qbittorrent\|torznab", "url", "apiKey", "username", "password", "name"}` | 200, verdict `status`, `code`, `detail`, `hint` ; 400 si valeur invalide (aucune requête sortante) |
| POST | `/api/setup/fix/{fixId}` | | `{"target": "<path>"}` ; `fixId` vaut `create_link_dir` | 200 `{}` ; 400 si le correctif est inconnu, si la cible n'est pas un dossier de liens configuré ou si elle est sous une racine de bibliothèque |
| GET | `/api/sources` | `sources list` | | 200, tableau |
| POST | `/api/sources/{name}/test` | `sources test` | `{}` | 200, résultat du test |
| GET | `/api/volumes` | `volumes list` | | 200, tableau |
| POST | `/api/volumes/{name}/probe` | `volumes probe` | `{}` | 200, résultat de la sonde |
| GET | `/api/volumes/{name}/commands` | `volumes commands` | | 200, lignes |
| GET | `/api/config` | `config get` | | 200, vue de configuration |
| PUT | `/api/config/settings/{key}` | `config set` | `{"value": <json>}` | 200, vue relue |
| DELETE | `/api/config/settings/{key}` | `config unset` | | 200, vue relue |
| PUT | `/api/config/lists/{list}/{itemId}` | `config item-set` | `{"element": {…}}` | 200, vue relue |
| DELETE | `/api/config/lists/{list}/{itemId}` | `config item-delete` | | 200, vue relue |
| POST | `/api/config/lists/{list}/{itemId}/unset` | `config item-unset` | `{}` | 200, vue relue |
| GET | `/api/jobs`, `/api/jobs/{id}` | suivi des jobs (hors registre) | | 200 |
| GET | `/healthz` | sonde | | 200 ou 503 |

Un job dont l'action panique passe `failed` avec `internal error` ; la valeur de la panique n'est écrite que masquée, dans le journal du serveur, qui reste en service. Un paramètre de requête inconnu est un 400 `usage`. Un chemin inconnu sous `/api/` est un 404 `not_found` ; une méthode inadaptée sur un chemin connu, un 405 avec `Allow`. Le `accept` du web répond `"action": "accepted"` là où la CLI répond le nom de la commande. `dedupe apply` du web applique une proposition ; le web n'a pas de `--all-accepted` : l'interface enchaîne les jobs depuis le navigateur, un par proposition acceptée.

### Jobs

Les actions longues (étapes, dedupe, repair) répondent 202 avec un job `{id, action, state, started_at, finished_at, result, error}`, `state` valant `running`, `done`, `failed` ou `cancelled`. `POST /api/jobs/{id}/cancel` arrête le job en cours : 200 avec le job (encore `running`, il passe `cancelled` dès que son travail rend la main, sans `result` ni `error`), 404 `not_found` si l'id est inconnu, 409 `job_not_running` s'il est déjà terminé ; un job qui finit avant de voir l'arrêt reste `done`. Ce qu'une étape avait déjà enregistré est conservé et sa relance reprend. Un seul job tourne à la fois : un second reçoit 409 `stage_running` (`another long action is running`) ; le verrou d'étape en base protège en plus contre un autre processus. Les 50 derniers jobs sont gardés en mémoire et perdus à l'arrêt ; le résultat durable est en base. Un job tourne dans le contexte du serveur : un arrêt l'annule. Pendant qu'une étape tourne, le job porte un objet `progress` `{done, total, processed, skipped, failed, current}`, absent tant que l'étape n'a rien publié ; `total` vaut 0 quand il est inconnu et le job garde son dernier instantané une fois terminé ou en échec. Ce que comptent `done`, `total` et `current` : `scan`, d'abord une racine à la fois (`done` : racines faites, `total` : nombre de racines, `current` : nom de la racine) avec, pendant son parcours, (`done` : fichiers média vus, `total` 0, `current` : nom du fichier), puis le contrôle des fichiers disparus (par racine), et enfin la lecture des métadonnées dans les noms (`done`, `total` : fichiers ; `current` : nom du fichier) ; `match`, une taille de fichier distincte à la fois (`total` : le nombre de tailles ; `current` : le nom d'un fichier de cette taille, suivi de `(cache)` quand la réponse vient du cache) ; `verify`, un candidat à la fois (infohash sur 12 caractères), avec `<infohash> — pieces X/Y` à chaque enregistrement de l'avancement (toutes les 64 pièces ou 5 s) ; `link` et `seed`, une proposition à la fois (infohash sur 12 caractères, ou `proposal N` si le candidat est introuvable), `seed` publiant `<infohash> — recheck` pendant l'attente du recontrôle qBittorrent (une heure au plus). L'avancement vit en mémoire : un redémarrage le perd, et la CLI n'affiche pas de progression.

### Erreurs

Corps `{"error": {"code", "message"}}`. Le message est celui de l'erreur typée reconnue ; une erreur inconnue donne `internal error` et le détail masqué n'est écrit que dans le journal du serveur. Un refus d'écriture de configuration (`/api/config/…`) ajoute `detail`, la raison du refus en anglais, sans valeur et masquée.

| Code | HTTP | CLI | Cas |
|---|---|---|---|
| `usage` | 400 (415 type de contenu, 413 corps) | 2 | requête ou valeur invalide |
| `confirmation_required` | 400 | 2 | `force` sans `confirm` |
| `unauthorized` | 401 | | jeton absent ou faux (sans compte) |
| `forbidden` | 403 | | `Host`, `Origin`, `Sec-Fetch-Site`, `X-Requested-With` |
| `not_found` | 404 | 1 | proposition, groupe, job, route |
| `method_not_allowed` | 405 | | |
| `stale_proposal` | 409 | 3 | proposition d'une génération périmée, candidat devenu `stale` |
| `not_configured` | 409 | 1 | composant absent (fournisseur, client, `dedupe.torrentRoots`) |
| `stage_running` | 409 | 1 | une autre étape ou un autre job tourne |
| `job_not_running` | 409 | | arrêt d'un job qui n'est plus en cours |
| `inspection_busy` | 409 | 1 | un examen des liens est encore en cours |
| `refused` | 422 | 4 | règle métier : litige à choisir, pack partiel, proposition non acceptée, non applicable, mauvaise nature, groupe incohérent, client en lecture seule, hors racines… |
| `secret_key_missing` | 409 | 1 | écriture d'un secret sans `NECROMANCIARR_SECRET_KEY` |
| `invalid_stored_config` | 422 | 1 | la configuration en base ne se charge pas |
| `failure` | 500 | 1 | erreur non typée |
| `shutting_down` | 503 | | le serveur s'arrête |

## Interface

Application Vue embarquée dans le binaire, un seul thème sombre anthracite, routage par fragment (`#/…`) : le serveur ne voit jamais l'onglet. Tout chemin sans extension sert `index.html`. Sans interface construite (`make ui` non lancé), une page « Interface non construite » (« Interface not built » en anglais, selon `language`, avec `<html lang>` assorti) est servie et l'API reste disponible.

| Onglet | Fragment | Équivalent CLI |
|---|---|---|
| Assistant | `#/assistant` | `config set`, `config item set` |
| Démarrage | `#/demarrage` | `doctor`, `status` |
| Propositions (défaut) | `#/propositions` | `proposals list/accept/reject/choose/accept-group/force` |
| Déduplication | `#/deduplication` | `dedupe plan/apply` |
| Liens | `#/liens` | `links list`, `repair scan/apply` |
| Étapes | `#/etapes` | `scan match verify link seed`, suivi des jobs avec leur progression, bouton « Arrêter » (avec confirmation) sur le job en cours ; bouton « Actualiser les recherches » (`match` sans le cache, ligne de résumé avec `cached_searches` quand il est non nul) |
| Sources | `#/sources` | `sources list/test` |
| Volumes | `#/volumes` | `volumes list/probe/commands` |
| Configuration | `#/configuration` | `config get/set/unset`, `config item set/delete/unset` |

- Mise en page : barre latérale à gauche (icônes seules de 768 à 1023 px, tiroir en dessous), contenu sur toute la largeur restante, barre d'outils par page, tableaux denses et triables, pastilles d'état (icône et texte, jamais la couleur seule). Sous 768 px chaque ligne devient une carte empilée, sans défilement horizontal.
- Liens : deux onglets. « Liens enregistrés » est paginé par le serveur (200 par page, `links list` avec `--limit` et `--offset`), filtrable par état, sans tri (ordre du serveur : `links list` n'a pas de paramètre de tri, et trier la seule page reçue donnerait un ordre trompeur, donc pas de tri par état par défaut) ; « Non comparé » marque un lien dont rien n'a été comparé, et un examen interrompu (`truncated`) est annoncé. « Réparations » liste les propositions `repair` ; l'application réelle d'une ligne exige de saisir `APPLIQUER` (`APPLY` en anglais), la simulation part directement ; les lignes ambiguës, perdues ou en attente d'un recontrôle du client sont listées mais non applicables.
- Sources : une ligne par source dans l'ordre de la chaîne (ordre, source, type, tracker, état, requêtes et téléchargements sur 24 h face au plafond, cache des capacités, dernière erreur traduite), sans tri. « Tester une source » teste l'indexeur choisi dans la barre d'outils, le bouton de ligne celui de la ligne ; les tests sont désactivés pendant qu'un test tourne, dont le résultat traduit s'affiche ensuite. Le fournisseur n'a pas de bouton de test. Propositions : la colonne Source et le filtre Source (appliqué par le serveur) sont toujours affichés.
- Volumes : une ligne par volume (volume, type, adresse, état, capacités, date de sonde) ; chaque capacité est une pastille qui dit en texte la fonction et oui ou non. « Sonder » sonde le volume choisi dans la barre d'outils, le bouton de ligne celui de la ligne ; les sondes sont désactivées pendant qu'une sonde tourne, dont le résultat traduit s'affiche ensuite. Le bouton Commandes affiche les lignes de `volumes commands` à copier. La pastille de l'onglet compte les volumes `broken` (`volumes_broken` de `GET /api/status`). `sftp trust` n'a pas d'équivalent dans l'interface. Liens : la colonne Volume donne le fournisseur du lien, « local » pour le disque local.
- Configuration : les réglages, puis une section par liste et les surcharges orphelines. Chaque valeur porte son origine (cross-seed, surcharge, ajout, défaut, environnement ou option, ces deux dernières verrouillées), un élément en dérive porte « Dérive ». Un secret s'affiche « Défini » ou « Non défini », jamais sa valeur ; dans le formulaire, le laisser vide garde la valeur enregistrée. « Revenir à cross-seed » retire une surcharge, « Supprimer » sur une surcharge rend la valeur de cross-seed, masque un élément de cross-seed ou supprime un ajout, après confirmation. Après une écriture, un bandeau « rechargement en cours » reste affiché (relecture jusqu'à 15 s environ) tant que `serve` n'a pas rouvert la configuration ; si la réouverture a échoué, il affiche l'erreur (`reloadError`) et l'ancienne configuration reste active.
- Sans compte, l'interface affiche l'écran de création du compte et demande le jeton ; il vit en mémoire de l'onglet, jamais dans le stockage du navigateur, et un jeton refusé l'efface. Avec un compte, elle affiche l'écran de connexion (mot de passe, puis clé de sécurité ou code TOTP si le compte en a ; bouton de connexion par clé d'accès). La page Compte (`#/compte`) change le mot de passe, gère les clés de sécurité et clés d'accès (ajout, renommage, suppression), le TOTP (secret et QR affichés une seule fois, confirmés par un code) et les sessions (« Se déconnecter », « Déconnecter partout »). Un 401 `session_required` ramène à la connexion ; une erreur de formulaire (`invalid_credentials`, `invalid_code`…) reste dans le formulaire, et un 429 `throttled` affiche le décompte de `Retry-After`.
- L'interface redirige vers l'Assistant tant que `torrentClients` est vide (sauf choix « Passer »), puis vers « Démarrage » au premier lancement (ni candidat ni proposition) ou tant que le diagnostic a un `fail`, sauf choix « Passer ».
- Force n'est actif que pour un `partial_annex` à l'étape `seeded_paused_incomplete`, avec confirmation ; accepter un `partial_pack` passe par une confirmation. `dedupe` et `repair` ont une case « simulation » (dry-run), cochée par défaut, et une confirmation avant d'appliquer pour de bon toutes les propositions acceptées (hors simulation). La page Déduplication va plus loin : « Appliquer les acceptées » ouvre toujours une fenêtre qui liste les propositions (le mode, simulation ou réel, est figé à l'ouverture) ; un remplacement réel, de masse ou d'une seule ligne, n'est envoyé qu'après la saisie du mot `APPLIQUER` (`APPLY` en anglais) ; une simulation d'une ligne part sans confirmation. Les octets à lire sont affichés avant toute acceptation, les lignes non applicables (ambiguë, copie isolée…) restent listées avec un bouton désactivé et leur motif.
- Langue des textes rendus : `language` (`fr` par défaut, ou `en`) fixe la langue des textes destinés à l'opérateur. Les codes d'erreur, les motifs (`reason`), les états, les noms de champs JSON, de commandes et d'options restent en anglais et ne changent jamais avec la langue ; seuls les textes changent : le `message` des erreurs (CLI `--json` et API), la sortie texte de la CLI et son aide d'usage, la `description` du registre des actions. `GET /api/status` porte `language`, que l'interface lit avant tout rendu. Une erreur non typée a un message fixe : « erreur interne (détail dans le journal du serveur) » côté API, dont le détail va au journal ; la CLI, qui n'a pas de journal, écrit « erreur interne » suivi du détail (en anglais) entre parenthèses. Les préfixes `error:` et `warning:` de la CLI restent en anglais : ce sont des marqueurs lisibles par un script. Le rapport de `doctor` (CLI `--json` et `POST /api/doctor/…`) porte `id`, `status`, `code` (stables) et `title`, `detail`, `hint` (traduits). Les avertissements de proposition (`GET /api/proposals`, `proposals list`, résultats de `force`, de `dedupe plan` et de `repair scan`) sont des objets `{"code", "text"}` : `code` est la clé stable du message (`warning.sources_changed`, `warning.application_failed.cross_device`…, `legacy.text` pour une ligne enregistrée avant le catalogue, rendue telle quelle), `text` son rendu dans la langue. Les motifs gardent leur code dans `reason` et `reasons` ; le libellé traduit est ajouté à côté : `reason_labels` (`{code: label}`) à côté de `reasons` dans le résultat d'une étape, `label` à côté de `reason` dans `held` de `status`, dans `excluded_files` d'une proposition et dans les détails dedupe et repair ; un code sans libellé est rendu tel quel. La sortie texte de la CLI affiche le libellé entre parenthèses après le code. Les codes de motif de `links list` sont stables (`link_missing`, `link_target_missing`, `link_inode_diverged`, `link_target_renamed`, `link_not_compared`, `link_replaced`, `link_resized`, `link_target_unreadable`, `link_inspection_failed`) ; `label` porte leur libellé traduit, et la CLI affiche `code (label)`. Les motifs d'une proposition dedupe sans remplacement (`details.reason`) sont `isolated_copy`, `hash_unavailable`, `no_link_kind`, `cross_device`, `link_kind_unsupported`, `link_probe_failed`, `remote_exec_required` et `no_atomic_replace`, avec `details.label` ; `details.warnings` liste les clés complètes des avertissements du plan (`warning.dedupe.unreliable_inode`…, `warning.no_client_recheck` ; la valeur courte `no_client_recheck` des anciennes lignes est encore lue), dont le texte est dans `warnings` de la proposition ; le détail `maintenance` d'une proposition (`GET /api/proposals`) porte le même `label`. `warnings` de `status`, du résultat d'une étape (mode cross-seed, `warning.crossseed.*`, `warning.multiple_clients`) et du résultat de `dedupe apply` et de `repair apply` sont des objets `{"code", "text"}`. Les conseils des fournisseurs de montage du diagnostic (`advice.mount.*`) sont rendus dans la langue. Les lignes déjà enregistrées avant cette version gardent leur texte d'origine (`legacy.text` ; un `details.reason` ancien est une phrase anglaise rendue telle quelle).
- Encore non traduits, chacun pour une raison précise : le détail entre parenthèses d'une erreur non typée dans la CLI, et le paramètre `error` des lignes du journal et de `warning.application_failed.detail` (texte `err.Error()` des couches basses : chemins, réponses de services, sans clé stable à traduire ; il est masqué avant affichage) ; le motif de sonde d'un lien dans les signes `✓`/`✗` du diagnostic `link-feasibility` (texte technique anglais du noyau ou du système de fichiers) ; les paramètres `error` du diagnostic (`doctor`) pour la même raison ; les avertissements de plan dedupe enregistrés par une version antérieure (`legacy.text`), qui ne peuvent pas être retrouvés sous une clé ; le détail du texte des erreurs d'usage après leur préfixe typé ; les tailles de la CLI s'écrivent toujours avec les unités anglaises (`GiB`), l'interface web suit la langue (`Gio`).
- Journal du serveur : lignes `slog` au format texte sur stderr (`time=… level=… msg="…" code=…`). `msg` est rendu dans la langue configurée, `code` est stable et jamais traduit : `job_failed`, `job_panicked`, `server_listening`, `non_loopback_warning`, `healthcheck_failed`, `api_internal_error`, `api_unauthorized`, `api_panicked` (panique d'un handler synchrone : réponse d'erreur interne générique, valeur et pile jamais renvoyées) et `http_server_error` (lignes de `http.Server.ErrorLog`). Chaque valeur de paramètre (détail d'erreur, adresse) est masquée avant rendu. `server_listening` part sur stdout (`msg="listening on http://<address>"`), les autres sur stderr ; `healthcheck` écrit le mot stable `ok` sur stdout (le même dans les deux langues : un script le lit comme `error:` et `warning:`), ou la ligne `healthcheck_failed` sur stderr (code de sortie 1). Un échec au démarrage de `serve` écrit toujours la ligne CLI simple `error: …`, sans `code`.
- En sortie texte, la CLI retire de tout ce qu'elle affiche les caractères de contrôle (ESC, séquences OSC et CSI, C1, NUL…), saut de ligne et tabulation exceptés : un nom de torrent ou une réponse de service ne peut pas piloter le terminal. La sortie `--json` n'est pas concernée (JSON échappe ces caractères).

### Assistant de premier démarrage

Quatre étapes, avec un indicateur « n/4 » : client qBittorrent, dossiers, fournisseur de bibliothèque, indexeurs. Les étapes qBittorrent et indexeurs ont un bouton « Tester » (`POST /api/setup/test`, sur les valeurs saisies, sans rien enregistrer) ; « Enregistrer » n'est actif qu'après un test `ok` ou `warn`. Les étapes dossiers et fournisseur s'enregistrent sans test. L'étape fournisseur exige une clé de tracker et son annonce. L'étape indexeurs est facultative (« Passer cette étape ») : le test de `kind` `torznab` ne lit que les capacités (`t=caps`) de l'indexeur saisi (`name`, `url` sans clé, `apiKey`), sans recherche, téléchargement ni quota ; l'enregistrement écrit `torznab/<name>`, complète `sourceOrder` seulement s'il est enregistré, et peut poser `prowlarr` (diagnostic seulement). L'assistant s'ouvre seul quand `torrentClients` est vide, ou par l'onglet Assistant. Chaque enregistrement recharge `serve` sans redémarrage (voir [02-configuration.md](02-configuration.md)) : l'écran final n'a rien à relancer.

Sur la page Démarrage, un dossier de liens local absent, signalé par le diagnostic, propose un bouton « Créer le dossier » (`POST /api/setup/fix/create_link_dir`, `mkdir -p` en `0750`), puis relance le contrôle.
