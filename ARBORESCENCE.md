# Arborescence du projet SoomCast

```text
SoomCast/
├── main.go                       # Interface graphique Fyne et démarrage de l'application
├── monitoring.go                 # Collecte SSH et analyse des métriques CPU, RAM et disque
├── main_test.go                  # Tests de gestion des commandes rapides
├── monitoring_test.go            # Tests d'analyse des métriques serveur
├── types.go                      # Types partagés et validation des adresses réseau
├── ssh.go                        # Connexions SSH, commandes parallèles et résultats
├── terminal.go                   # Session SSH interactive avec pseudo-terminal (PTY)
├── store.go                      # Persistance locale des machines dans SQLite
├── types_test.go                 # Tests des types et de la normalisation d'adresse
├── ssh_test.go                   # Tests des fonctions liées à SSH
├── store_test.go                 # Tests de la persistance SQLite
├── Dockerfile                    # Construction et exécution dans un conteneur
├── docker-compose.yml            # Configuration du lancement Docker Compose
├── go.mod                        # Module Go et dépendances directes
├── go.sum                        # Versions et sommes de contrôle des dépendances
├── README.md                     # Présentation, prérequis et instructions
├── LICENSE                       # Licence du projet
├── .gitignore                    # Fichiers et données locales exclus de Git
└── data/                         # Données locales, ignorées par Git
    ├── soomcast.db               # Base SQLite des machines et secrets chiffrés
    └── config/
        └── fyne/
            └── com.soomcast.desktop/
                └── preferences.json  # Préférences locales de Fyne
```

Les fichiers sous `data/` sont créés ou utilisés à l'exécution et peuvent ne pas
être présents dans une nouvelle installation. Les mots de passe de la base sont
chiffrés avec `SOOMCAST_MASTER_KEY`; gardez cette clé hors du dépôt et ne partagez
pas le dossier `data/`.

## Rôle des fichiers Go

- `main.go` construit l'interface, gère les machines, l'éditeur multi-machines
  et les onglets, puis déclenche les opérations depuis l'application.
- `types.go` définit les données partagées (dont le chemin de clé SSH) et
  normalise les adresses en `IP:port`.
- `ssh.go` exécute les commandes et écrit les fichiers sur les machines
  sélectionnées en parallèle, puis rassemble les résultats.
- `monitoring.go` collecte en parallèle les métriques CPU, mémoire et disque
  des machines, puis valide et analyse les données reçues.
- `terminal.go` ouvre une session SSH interactive avec un PTY pour les programmes
  comme `nano`, qui ont besoin d'un véritable terminal.
- `store.go` crée et utilise la base SQLite locale; il chiffre les mots de passe
  et migre les anciennes valeurs enregistrées en clair.
- Les fichiers `*_test.go` vérifient les fonctionnalités de leurs fichiers Go
  associés.
