# SoomCast

Application de bureau Fyne pour administrer plusieurs machines Linux via SSH. Ajoutez vos machines dans l'interface; elles seront conservées dans la base locale. Sélectionnez les machines avant d'exécuter une commande : les connexions SSH sont lancées en parallèle, hors du thread UI.

Les mots de passe peuvent être saisis lors de l'ajout ou fournis par la variable d'environnement `SOOMCAST_SSH_PASS`. Les clés d'hôte sont vérifiées avec `~/.ssh/known_hosts` : connectez-vous d'abord aux hôtes avec le client SSH habituel et vérifiez leurs clés.

Les machines et leurs mots de passe sont stockés dans `data/soomcast.db` (SQLite). Le dossier `data/` est exclu de Git et protégé par les permissions du compte utilisateur. Les mots de passe sont enregistrés en clair dans cette base locale : protégez-en la copie et ne la partagez pas.

La case « Exécuter avec sudo » est facultative et décochée par défaut. Elle transmet le mot de passe SSH à `sudo`; le compte distant doit être autorisé à utiliser `sudo` et utiliser le même mot de passe.

## Compiler et lancer

```sh
go mod tidy
go build -o SoomCast .
./SoomCast
```

Ou lancer directement avec `go run .`. Sur Linux, Fyne nécessite un compilateur C et les bibliothèques de développement OpenGL et X11/Wayland.

## Utiliser Docker

Le Dockerfile installe les dépendances natives, compile l'application et fournit les bibliothèques nécessaires à son exécution :

```sh
mkdir -p data
xhost +si:localuser:"$(id -un)"
SOOMCAST_UID="$(id -u)" SOOMCAST_GID="$(id -g)" docker compose up --build
xhost -si:localuser:"$(id -un)"
```

Cette commande suppose une session graphique X11 ou XWayland. Elle monte `data/` dans le conteneur pour conserver la base entre les lancements, et utilise l'UID/GID de l'utilisateur hôte pour garder les fichiers accessibles. `SOOMCAST_SSH_PASS`, si définie dans le shell, est transmise au conteneur sans être enregistrée dans le YAML.
