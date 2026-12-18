# SoomCast

Application de bureau Fyne pour administrer plusieurs machines Linux via SSH.
Les machines sont conservées dans une base SQLite locale; les commandes
sélectionnées sont exécutées en parallèle. L'interface permet l'authentification
par mot de passe, clé privée SSH non chiffrée, ou les deux.
L'onglet « État des serveurs » affiche les jauges CPU, mémoire et espace utilisé
sur le système de fichiers racine (`/`) de chaque machine enregistrée. Un bouton
« Ajouter Docker » sur chaque carte active un indicateur persistant du nombre de
conteneurs total et en cours; l'indicateur reste propre à chaque machine. Les
métriques sont collectées en parallèle toutes les 15 secondes tant que cet
onglet est ouvert. L'absence ou l'inaccessibilité de Docker n'empêche pas
l'affichage des autres métriques.
Pour les programmes interactifs comme `nano`, sélectionnez une seule machine et
ouvrez « Terminal SSH »; la commande s'y saisit directement.
Les commandes rapides sous la zone de saisie sont personnalisables : ouvrez le
crayon pour ajouter une commande avec le champ et le bouton « + », ou supprimer
une commande avec l'icône de corbeille. La liste est conservée dans les
préférences locales de Fyne; les commandes `uptime -p`, `df -h` et `docker ps`
sont proposées par défaut au premier lancement.
Pour déployer le même fichier de configuration sur plusieurs machines,
sélectionnez-les puis ouvrez « Éditeur multi-machines ». Saisissez le chemin et
le contenu une seule fois; SoomCast confirme les machines ciblées avant
l'écriture parallèle. L'option `sudo` est activée par défaut dans cet éditeur.
Les écritures privilégiées utilisent un fichier temporaire SFTP distant, retiré
après l'opération, afin que le contenu ne soit pas envoyé à `sudo` comme entrée
de mot de passe.

Les clés d'hôte sont vérifiées avec `~/.ssh/known_hosts`. Connectez-vous d'abord
aux hôtes avec votre client SSH habituel et vérifiez leurs clés.

## Sécurité des identifiants

Les mots de passe enregistrés dans `data/soomcast.db` sont chiffrés avec
AES-256-GCM. La clé de chiffrement est dérivée de `SOOMCAST_MASTER_KEY` avec
Argon2id. Générez une clé aléatoire **une seule fois** et gardez-en une
sauvegarde dans un gestionnaire de secrets :

```sh
openssl rand -base64 32
```

À chaque session, chargez la même valeur depuis votre gestionnaire de secrets
sans l'afficher dans l'historique du shell :

```sh
printf 'SOOMCAST_MASTER_KEY: '
read -rs SOOMCAST_MASTER_KEY
export SOOMCAST_MASTER_KEY
printf '\n'
```

Ne régénérez jamais la clé après avoir enregistré des mots de passe. Si elle est
absente, l'interface affiche
un avertissement : les mots de passe déjà chiffrés sont inaccessibles tant que
la clé manque et il est impossible d'enregistrer un nouveau mot de passe. Les machines configurées
avec une clé SSH ou `SOOMCAST_SSH_PASS` peuvent toujours être utilisées. La
perte de `SOOMCAST_MASTER_KEY` rend les mots de passe enregistrés irrécupérables.

Les anciennes bases avec mots de passe en clair sont migrées au démarrage si
`SOOMCAST_MASTER_KEY` est définie. Sans cette clé, SoomCast refuse de les ouvrir
et indique comment procéder. La variable `SOOMCAST_SSH_PASS` reste disponible
comme mot de passe SSH de repli, mais sa valeur n'est pas copiée dans SQLite.
`data/` est ignoré par Git et protégé par les permissions du compte utilisateur;
ne partagez pas ce dossier.

La case « Exécuter avec sudo » est facultative et décochée par défaut. Elle
utilise le mot de passe SSH (ou `SOOMCAST_SSH_PASS`) pour `sudo`; l'authentification
par clé seule nécessite donc un mot de passe disponible pour sudo.

## Compilation et exécution natives (recommandé)

Le lancement natif est recommandé pour une interface graphique Fyne. Sur Linux,
installez Go, un compilateur C, `pkg-config` et les bibliothèques de développement
OpenGL et X11/Wayland requises par Fyne. Puis, depuis la racine du dépôt :

```sh
go mod tidy
printf 'SOOMCAST_MASTER_KEY: '
read -rs SOOMCAST_MASTER_KEY
export SOOMCAST_MASTER_KEY
printf '\n'
go run .
```

Pour construire puis lancer un binaire :

```sh
go build -o SoomCast .
./SoomCast
```

Configurez `SOOMCAST_MASTER_KEY` dans votre environnement persistant avant les
prochains lancements. Vous pouvez aussi définir `SOOMCAST_SSH_PASS` si vous
souhaitez utiliser le mot de passe SSH de repli. Dans l'interface, le chemin de
la clé privée SSH est facultatif.

## Utiliser Docker

Le `Dockerfile` utilise deux étapes : une image Go avec les dépendances natives
pour compiler, puis une image Debian réduite avec les bibliothèques d'exécution.
La compilation native reste préférable pour le bureau. Docker peut aussi servir
à compiler un binaire Linux :

```sh
docker build --target build -t soomcast-builder .
container_id="$(docker create soomcast-builder)"
docker cp "$container_id:/out/soomcast" ./SoomCast
docker rm "$container_id"
```

Pour lancer l'interface depuis le conteneur, `docker compose` partage le socket
X11/XWayland, `data/` et `~/.ssh/known_hosts`. Cette configuration utilise
XWayland sur une session Wayland; elle ne monte pas directement le socket
Wayland. Depuis une session graphique X11 ou Wayland avec XWayland :

```sh
mkdir -p data
printf 'SOOMCAST_MASTER_KEY: '
read -rs SOOMCAST_MASTER_KEY
export SOOMCAST_MASTER_KEY
printf '\n'
xhost +si:localuser:"$(id -un)"
SOOMCAST_UID="$(id -u)" SOOMCAST_GID="$(id -g)" docker compose up --build
xhost -si:localuser:"$(id -un)"
```

Compose transmet `SOOMCAST_MASTER_KEY` et, si elle est définie,
`SOOMCAST_SSH_PASS` au conteneur sans les enregistrer dans le fichier YAML.
Utilisez la même clé maître que pour les lancements natifs partageant le même
dossier `data/`.
Le formulaire attend un chemin visible depuis le conteneur. Compose ne monte pas
de clé privée SSH par défaut; si nécessaire, ajoutez uniquement le fichier de
clé concerné comme volume en lecture seule et utilisez son chemin dans le
conteneur. Évitez de monter l'ensemble de `~/.ssh`.

## Tests

Pour formater, analyser et tester le code :

```sh
gofmt -w main.go types.go ssh.go store.go *_test.go
go vet ./...
go test -v ./...
```

Voir [ARBORESCENCE.md](ARBORESCENCE.md) pour le rôle des fichiers du projet.
