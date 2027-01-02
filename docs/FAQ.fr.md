# Questions fréquentes

Des réponses courtes aux questions qui reviennent le plus. Le [guide d'utilisation](GUIDE.fr.md) donne le détail, étape par étape.

## Installation

### De quel matériel ai-je besoin ?

Un processeur 64 bits (x86-64 ou ARMv8) à 2 cœurs, 2 Go de mémoire, un disque système de 16 Go et au moins un disque de données. 8 Go de mémoire et un SSD séparé pour le système sont un bon départ ; ZFS, les machines virtuelles et de nombreuses applications Docker en demandent plus. La [page matériel](HARDWARE.md) liste ce qui a été testé.

### Quel fichier télécharger ?

- `strataos-<version>-amd64.iso` pour un PC ou un serveur (BIOS et UEFI) ;
- `strataos-<version>-arm64.iso` pour une carte ou un serveur ARM 64 bits qui démarre en UEFI ;
- `strataos-<version>-raspberrypi.img.xz` pour un Raspberry Pi 5, 500, CM5, 4, 400, CM4 ou 3 ;
- `strataos_<version>_<arch>.deb` pour ajouter StrataOS à un système Debian 13 existant.

### L'installation efface-t-elle mes disques ?

Seulement le disque système. Quand la machine a plusieurs disques, l'installation demande lequel reçoit le système ; ce disque est effacé et les autres ne sont pas touchés. Des disques qui contiennent déjà des données peuvent être repris ensuite avec Stockage → Volumes → **Importer un système de fichiers existant** (ou en important un pool ZFS), sans les formater.

### Puis-je installer StrataOS en français ?

Oui. Le premier écran du menu de démarrage demande la langue : choisissez « StrataOS - Français ». Les questions de l'installation, le clavier (AZERTY) et le premier réglage dans l'interface web sont alors en français. Sur une machine arm64, l'installateur lui-même reste en anglais (les consoles série ne savent pas afficher les autres langues) ; le NAS et son premier réglage sont bien en français.

### Puis-je installer StrataOS sur Debian 12, Ubuntu ou une autre distribution ?

Non. StrataOS est conçu pour Debian 13 (trixie) et ses paquets. Sur un système Debian 13 existant, installez le paquet `.deb` avec `sudo apt install ./strataos_<version>_<arch>.deb`.

### Et Debian 14 ?

Debian 14 (forky) n'est pas encore sortie. Le même paquet StrataOS s'installe et fonctionne déjà sur sa version de test, à part quelques paquets qui manquent pour l'instant dans Debian elle-même (par exemple rclone, utilisé par la synchronisation cloud). Quand Debian 14 sortira, le passage de 13 à 14 se fera à la main, en suivant [DEBIAN-14.md](DEBIAN-14.md) ; il n'y a pas de bouton pour cela. D'ici là, restez sur Debian 13.

### Où est l'interface web ?

À l'adresse `https://<adresse>:7443` en HTTPS (recommandé), ou `http://<adresse>:7070` en HTTP non chiffré depuis votre réseau local (Paramètres → Sécurité → *Accès HTTP non chiffré à l'interface* : réseau local uniquement par défaut, HTTPS uniquement, ou partout). L'écran de la machine affiche l'adresse au démarrage. En HTTPS, le certificat est auto-signé tant que vous n'importez pas le vôtre ou n'en obtenez pas un de Let's Encrypt : le navigateur vous avertit la première fois. Le certificat Let's Encrypt est demandé par le challenge HTTP-01 (port 80 redirigé) ou DNS-01 (un jeton API Cloudflare, aucune redirection de port nécessaire).

### J'ai installé StrataOS mais je ne le trouve pas sur le réseau.

Vérifiez le câble réseau et regardez l'adresse sur l'écran de la machine. Sans écran, consultez la liste des appareils de votre box. Sur un Raspberry Pi, le premier démarrage prend deux à trois minutes, le temps que le système s'étende à toute la carte. Depuis une console, `systemctl status strata` indique si le service tourne.

## Disques et RAID

### Quel type de stockage choisir ?

| Vous avez | Un bon choix |
|---|---|
| 1 disque | Un volume simple (ext4, XFS ou Btrfs). Aucune protection contre une panne de disque : sauvegardez-le. |
| 2 disques | RAID 1 (mdadm) ou un volume Btrfs RAID 1 : tout est écrit deux fois. |
| 3 disques ou plus | RAID 5 (un disque peut tomber en panne), ou un pool ZFS RAIDZ. |
| 4 disques ou plus | RAID 6 ou RAIDZ2 (deux disques peuvent tomber en panne), ou Btrfs RAID 10. |
| Beaucoup de mémoire et l'envie de sommes de contrôle partout | ZFS (Stockage → ZFS, installé en un clic). |

Btrfs et ZFS ajoutent les snapshots et des sommes de contrôle qui détectent les données abîmées. Btrfs tire aussi bien parti de disques de tailles différentes. Le RAID mdadm utilise la taille du plus petit disque sur chaque disque.

### Le RAID est-il une sauvegarde ?

Non. Le RAID permet au NAS de continuer à fonctionner quand un disque tombe en panne. Il ne protège ni d'un fichier supprimé, ni d'un rançongiciel, ni d'un incendie, ni d'un vol. Pour cela, il faut des snapshots et des sauvegardes (voir plus bas).

### Puis-je ajouter un disque plus tard ?

Oui. Une grappe mdadm s'agrandit : ajoutez le nouveau disque comme disque de secours, puis **Agrandir** la grappe (la restructuration peut prendre des heures) et agrandissez le volume. Un pool ZFS s'agrandit en ajoutant un autre vdev, et les groupes de volumes LVM peuvent être étendus. Prévoyez l'organisation dès le départ si vous le pouvez : c'est plus simple.

### Comment savoir qu'un disque va lâcher ?

Chaque carte de Stockage → Disques donne un verdict d'après l'historique SMART du disque : En bonne santé, À surveiller, À remplacer dans les semaines qui viennent ou À remplacer maintenant, avec la raison en une phrase et un graphique sur 30 jours. Les règles sont prudentes (d'anciens dégâts qui n'augmentent pas sont seulement « à surveiller »). Un disque à remplacer apparaît dans les « choses à regarder » de la Vue d'ensemble, avec une seule notification ; **Remplacer ce disque** ouvre l'assistant de remplacement. Aucune prédiction n'attrape toutes les pannes : gardez vos sauvegardes.

### À quelle fréquence mes disques sont-ils testés, et comment le changer ?

Avec le plan de maintenance recommandé de la première configuration : un test SMART rapide chaque dimanche à 4 h et un test complet le 22 de chaque mois à 5 h. Stockage → Disques → **Plans de test** montre ces plans et permet de changer leurs jours, leur heure et leurs disques, d'en ajouter ou d'en mettre un en pause ; les résultats de chaque disque sont en dessous, et un test en échec envoie une notification. Un test rapide ne réveille pas un disque en veille testé dans les 30 derniers jours.

### Comment remplacer un disque en panne ?

Stockage → Disques → **Remplacer** sur la carte du disque (le même assistant s'ouvre depuis un avertissement SMART, une grappe dégradée ou le conseiller de sécurité). Il vous dit ce que contient le disque et combien d'autres disques peuvent encore tomber en panne, ajoute d'abord le nouveau disque quand l'ancien fonctionne encore, montre la reconstruction avec le temps restant, puis vous indique quel disque retirer (numéro de série, et le voyant de sa baie quand le boîtier le permet). Vous recevez une notification au début de la reconstruction et une à la fin. Lancez un **test de burn-in** sur les disques neufs avant de leur confier des données.

### Puis-je utiliser des disques USB ?

Pour les sauvegardes, oui. Pour une grappe RAID, évitez-les si possible : certains boîtiers USB cachent les données SMART ou se déconnectent sous la charge. Sur un Raspberry Pi, préférez des disques avec leur propre alimentation ou un hub alimenté.

### Comment débrancher un disque USB sans risque ?

Cliquez sur **Éjecter** dans Stockage → Stockage externe, ou dans le menu des disques externes de la barre du haut. StrataOS dit ce qu'il va arrêter (dossiers partagés sur le disque, applications qui l'utilisent) et demande d'abord, puis affiche **Vous pouvez le débrancher**. Pendant qu'une sauvegarde tourne sur le disque, il refuse et dit pourquoi : attendez la fin de la sauvegarde, ou arrêtez-la dans Sauvegarde.

### Pourquoi l'assistant ne propose-t-il pas mon disque USB pour le stockage ?

Exprès : un disque USB sert aux sauvegardes, et le mettre dans le stockage l'effacerait et limiterait la place au plus petit disque. Les disques USB sont listés à part, « gardés pour les sauvegardes » ; Sauvegarde → Disque USB les utilise.

### J'ai fermé l'onglet pendant la création du stockage.

Rien n'est perdu : la création tourne sur le NAS. Reconnectez-vous : l'assistant la suit jusqu'au bout, ou propose **Terminer** si elle a été interrompue avec les disques prêts.

### Ceph peut-il garder mes données dans deux bâtiments ?

Oui, en mode avancé (page Ceph → **Sites**). Des bâtiments reliés par une fibre rapide (quelques millisecondes) peuvent partager un seul cluster Ceph étendu sur 2 ou 3 sites : perdre un bâtiment ne perd rien. Pour des sites éloignés, chacun a son propre cluster et les volumes, disques de VM et dossiers CephFS sont copiés en miroir vers l'autre toutes les quelques minutes ou heures ; la bascule se fait à la main avec **Prendre le relais**. **Mesurer les liaisons** indique ce qui convient. Voir le guide, section 24.

## Sauvegardes

### Qu'est-ce que la règle 3-2-1 ?

Gardez **3** copies de vos données, sur **2** types de supports différents, dont **1** hors site. Avec StrataOS, par exemple : les fichiers sur le NAS, des snapshots sur le NAS pour annuler rapidement, une sauvegarde versionnée sur un disque USB, et une autre dans le cloud ou sur un second NAS chez un proche.

### La Vue d'ensemble dit « 2 bonnes copies » alors que j'ai 3 sauvegardes.

Une copie ne compte que si elle marche : une sauvegarde dont la dernière exécution a échoué, qui ne tourne plus depuis longtemps ou dont le disque USB est débranché est écartée, et la carte Protection dit pourquoi en une ligne. Rebranchez le disque ou relancez la sauvegarde : elle compte de nouveau dès qu'elle a marché.

### Quel type de sauvegarde choisir ?

- **Sauvegarde versionnée** (restic) : chiffrée, dédupliquée, avec historique. Le meilleur choix par défaut, vers un dossier, un disque USB, un serveur SFTP, un stockage S3 ou un coffre sur un autre StrataOS.
- **Copie de fichiers** (rsync) : un miroir simple, lisible partout, mais sans historique.
- **Réplication ZFS** : pour les datasets ZFS, vers un autre pool ou un autre hôte ZFS. Le mode « récupérer » met les sauvegardes hors de portée de la source.
- **Sauvegarder un autre NAS** : ce NAS récupère les dossiers d'un autre NAS (rsync, SSH ou SMB).
- **Dépôt de sauvegarde** : une sauvegarde versionnée dont la destination est partagée par plusieurs tâches et plusieurs NAS. Les machines virtuelles et les conteneurs y sont rangés en images dédupliquées (une deuxième VM créée depuis le même modèle coûte peu), le dépôt est vérifié selon un planning, et on peut récupérer des fichiers isolés depuis le disque d'une VM.

La synchronisation bidirectionnelle et la synchronisation cloud gardent des dossiers identiques, mais propagent aussi les suppressions : elles ne remplacent pas une sauvegarde.

### Que se passe-t-il si je perds le mot de passe restic ?

La sauvegarde ne peut pas être restaurée : personne, StrataOS compris, ne peut la déchiffrer. Gardez le mot de passe en lieu sûr, hors du NAS. StrataOS teste aussi chaque mois la restauration de quelques fichiers de chaque sauvegarde, et **Restaurer…** dans Sauvegarde vous permet de vérifier vous-même.

### La hiérarchisation a mis mes fichiers dans le cloud : sont-ils encore sauvegardés ?

Les sauvegardes du NAS laissent de côté les fichiers gardés dans le cloud : les copies faites avant le départ d'un fichier restent, mais aucune nouvelle version n'est faite tant qu'il est dans le cloud, donc la copie du cloud est sa seule copie récente. Choisissez un stockage fiable, avec versions s'il les propose, et gardez une sauvegarde de configuration avec ses secrets : elle contient la clé de chiffrement, sans laquelle les fichiers du cloud ne peuvent pas être relus. Pour tout remettre sur le NAS : **Tout rapatrier** (Hiérarchisation vers le cloud).

### Un fichier gardé dans le cloud affiche « permission refusée ».

Le stockage cloud est injoignable (réseau, clés, service en panne), ou un programme qui lit des dossiers entiers (rsync, restic, rclone, un antivirus) a voulu l'ouvrir : ces programmes sont refusés au lieu de tout rapatrier. Rien n'est perdu : le fichier s'ouvre de nouveau dès que le cloud répond. La page Hiérarchisation vers le cloud montre l'état du stockage et les événements récents.

### Les sauvegardes contiennent-elles mes réglages ?

Pas par défaut. Paramètres → **Sauvegarde de la configuration** exporte les réglages, comptes, dossiers partagés, tâches et applications (pas vos fichiers), et peut en faire une copie chaque jour. Choisissez un dossier partagé qui est lui-même sauvegardé.

### Je débute : comment atteindre le 3-2-1 sans tout lire ?

Dans Sauvegarde, cliquez sur **Atteindre le 3-2-1** sur la carte 3-2-1. L'assistant indique la copie qui manque, demande seulement où elle va (un disque USB, le coffre du NAS StrataOS d'un proche ou un bucket dans le cloud) et crée une sauvegarde chiffrée qui tourne chaque nuit. Notez le mot de passe qu'il affiche : c'est le seul moyen de lire la sauvegarde si le NAS est perdu.

### Puis-je voir depuis le NAS si les ordinateurs de la famille sont sauvegardés ?

Oui : Sauvegarde → **Ordinateurs** liste tous les ordinateurs qui se sauvegardent ici (application StrataOS ou Time Machine) avec leur dernière sauvegarde et leur état, et vous êtes prévenu quand l'un d'eux n'a pas été sauvegardé depuis 7 jours. De là, vous pouvez aussi renvoyer un fichier vers un ordinateur, ou le télécharger.

### Le NAS peut-il sauvegarder mon Gmail, Outlook ou OneDrive, ou toute une entreprise Microsoft 365 / Google Workspace ?

Oui : Sauvegarde → **Comptes Microsoft 365 et Google**. Le NAS lit les mails, contacts, agendas et fichiers par les interfaces officielles de Microsoft et Google, en lecture seule, et les garde en fichiers ordinaires avec leurs versions précédentes. Il faut d'abord enregistrer une appli gratuite dans votre propre compte Microsoft ou Google (une dizaine de minutes, l'assistant montre chaque étape) : StrataOS ne peut pas en livrer une pour tout le monde. Voir le guide, section 9.

### Pourquoi dois-je enregistrer moi-même une appli chez Microsoft ou Google ?

Microsoft et Google ne laissent une appli lire une boîte mail que si elle est enregistrée chez eux. Une appli StrataOS commune aurait besoin d'un secret que n'importe qui pourrait lire dans le programme, et une seule décision de Microsoft ou Google pourrait la couper pour tous les NAS d'un coup. Votre propre appli vous appartient : seul votre NAS l'utilise, et vous pouvez la retirer quand vous voulez.

### Puis-je décider depuis le NAS de ce que les ordinateurs sauvegardent, sans toucher à chacun ?

Oui : Sauvegarde → **Ordinateurs** → **Nouveau plan de sauvegarde**. Choisissez les dossiers (Documents, Bureau, Images… : trouvés aussi bien sous Windows que sur Mac et Linux), la fréquence, les heures, la durée de conservation des versions précédentes et ce qu'il faut exclure, et pour quels comptes. Chaque ordinateur dont l'application StrataOS est à jour suit son plan en quelques minutes, et la sauvegarde s'active d'elle-même, même là où personne ne l'avait réglée. Verrouillez le plan si ses utilisateurs ne doivent pas la désactiver.

### Un ordinateur est mort : comment récupérer ses fichiers sur le nouveau ?

Associez le nouvel ordinateur au NAS. Puis, sur lui : « Cet ordinateur » → **Restaurer** → **Fichiers de** → la sauvegarde de l'ancien ordinateur → **Tout restaurer** ; ou depuis le NAS : Sauvegarde → Ordinateurs → le nouvel ordinateur → **Restaurer** → **Fichiers de** l'ancien → **Tout restaurer**. Les Documents vont dans Documents, le Bureau dans le Bureau ; rien de ce qui est déjà sur le nouvel ordinateur n'est écrasé.

### Et si le disque système du NAS lâche ?

Vos fichiers sur les disques de données sont saufs. Préparez dès maintenant la carte **Secours du NAS** dans Sauvegarde : une sauvegarde du système chaque semaine sur un disque de données (et hors site), et une clé USB de secours créée depuis l'interface. Le jour venu, remplacez le disque, démarrez sur la clé et choisissez « Restore a StrataOS system backup » : le NAS revient comme avant. Si les disques de données peuvent être perdus aussi (incendie, vol), cochez **Mettre aussi la sauvegarde système sur la clé** en la créant : la clé porte alors la sauvegarde système, chiffrée avec une phrase de passe de votre choix, et restaure le NAS à elle seule.

### Mes notes sont-elles sauvegardées ?

Les notes de l'application Notes sont dans la **sauvegarde de la configuration** quand elle inclut les secrets (elles sont chiffrées avec sa phrase de passe), sans leurs pièces jointes ni leurs anciennes versions. Activez la sauvegarde quotidienne de la configuration avec les secrets, dans un dossier partagé lui-même sauvegardé. Vous pouvez aussi télécharger chaque note en fichier Markdown.

### Mon budget est-il sauvegardé ? StrataOS se connecte-t-il à ma banque ?

Les budgets de l'application Budget sont dans la **sauvegarde de la configuration** quand elle inclut les secrets (chiffrés avec sa phrase de passe). StrataOS ne se connecte jamais à une banque et ne garde aucun mot de passe bancaire : vous téléchargez les relevés sur le site de votre banque et importez les fichiers (CSV, OFX ou QIF).

### StrataOS peut-il me prévenir de la fin d'une garantie et m'aider avec l'assurance ?

Oui : **Garanties et factures** garde vos objets avec leur facture, leur numéro de série et leur fin de garantie, vous prévient un mois avant la fin d'une garantie, et exporte un PDF avec photos et valeurs pour l'assurance. Voir le guide, section 14.

### Les papiers de « Mes papiers » sont-ils sauvegardés ?

Seulement si leur dossier est dans une sauvegarde. Un administrateur ouvre Mes papiers → bouton engrenage → **Sauvegarde** et ajoute les papiers à une sauvegarde de dossiers en un clic. La sauvegarde de la configuration ne les contient pas (ce sont des fichiers, souvent gros).

### Mes prêts (application Prêts) sont-ils sauvegardés ?

Les prêts sont dans la **sauvegarde de la configuration** quand elle inclut les secrets (ils sont chiffrés avec sa phrase de passe), sans leurs photos. Activez la sauvegarde quotidienne de la configuration avec les secrets, dans un dossier partagé qui est lui-même sauvegardé.

### Mes carnets d'entretien et leurs factures sont-ils sauvegardés ?

Les carnets de l'application Entretien (historique, rappels, kilométrage) sont dans la **sauvegarde de la configuration** quand elle inclut les secrets (chiffrés avec sa phrase de passe), mais pas les fichiers des factures. Activez la sauvegarde quotidienne de la configuration avec les secrets dans un dossier partagé lui-même sauvegardé, et gardez aussi une copie des factures importantes dans un dossier partagé. Chaque carnet peut aussi être téléchargé en tableur (CSV).

### L'application Cagnotte peut-elle rembourser les gens ?

Non. La Cagnotte tient seulement les comptes des dépenses partagées et dit qui doit combien à qui, avec le moins de remboursements possible. Vous vous remboursez comme d'habitude (espèces, virement…), puis appuyez sur **Marquer comme payé** pour que les soldes soient à jour. Aucune coordonnée bancaire n'est demandée ni gardée.

### StrataOS peut-il garder les vaccins et rendez-vous médicaux de la famille, en privé ?

Oui : **Carnet de santé** garde un carnet par personne avec les vaccins, rendez-vous, ordonnances (avec leur scan), bilans et allergies, et envoie un rappel par e-mail avant un rappel de vaccin ou un rendez-vous. Un carnet est privé pour le compte qui l'a créé, administrateurs compris, jusqu'à ce que son propriétaire le partage (par exemple avec l'autre parent). Ce n'est pas un avis médical. Voir le guide, section 14.

### StrataOS peut-il me dire ce que coûtent nos abonnements ?

Oui : **Abonnements** additionne par mois et par an les abonnements de la famille (streaming, téléphone, internet, assurances…), et vous prévient avant un renouvellement annuel ou la fin d'un engagement, pour résilier à temps. Il ne fait que suivre : rien n'est payé ni résilié depuis le NAS. Voir le guide, section 14.

### La messagerie familiale est-elle privée ? Est-elle chiffrée ?

Seules les personnes d'une conversation peuvent la lire, administrateurs compris. Les messages sont gardés sur le NAS, mais ils ne sont **pas chiffrés de bout en bout** : qui gère les disques ou le système du NAS pourrait les lire. Les messages (pas les photos et fichiers) sont dans la sauvegarde de la configuration faite avec les secrets, chiffrés avec sa phrase de passe.

### Puis-je envoyer un message vocal dans la messagerie, ou retrouver un ancien message ?

Oui. Quand la zone de message est vide, le bouton micro enregistre un message vocal (5 minutes au plus par défaut ; il faut **https://** ou l'application Android). Si la transcription de la parole est installée sur le NAS, **Afficher le texte** écrit ce qui a été dit. La zone de recherche au-dessus des conversations trouve des messages dans toutes vos conversations, la loupe dans une conversation cherche seulement dans celle-ci. Voir le guide, section « Messagerie familiale ».

### Ma bibliothèque de la maison est-elle sauvegardée ?

La liste (titres, étagères, partages) est dans la **sauvegarde de la configuration** quand elle inclut les secrets (chiffrée avec sa phrase de passe), sans les couvertures. Activez la sauvegarde quotidienne de la configuration avec les secrets, dans un dossier partagé qui est lui-même sauvegardé.

### Qu'est-ce que la Bibliothèque de la maison envoie sur Internet ?

Seulement l'ISBN d'un livre que vous scannez ou saisissez, à Open Library (Internet Archive), pour remplir ses informations et sa couverture. Les films, les jeux et le reste ne sont pas recherchés. Un administrateur peut le désactiver dans les réglages de la page Bibliothèque de la maison.

### Qui voit les devoirs et l'emploi du temps de mes enfants ?

Seulement vous, le compte de l'enfant si vous en avez lié un, et les personnes ou groupes choisis avec le bouton de partage du profil de l'enfant. Les autres comptes, administrateurs compris, ne les voient pas dans l'interface. Les événements scolaires sont aussi dans l'Agenda, dans un calendrier vu par les mêmes personnes. Les profils sont dans la **sauvegarde de la configuration** quand elle inclut les secrets (chiffrés avec sa phrase de passe).

## Mises à jour et retour en arrière

### Comment mettre à jour StrataOS ?

Mises à jour → **Mettre à jour StrataOS**. StrataOS se met à jour depuis son dépôt de paquets signé ; les mises à jour de Debian sont listées sur la même page. Les systèmes installés en version 0.4 ou antérieure doivent installer une fois à la main le paquet 0.5.

### Et si une mise à jour se passe mal ?

Un **point de restauration** est créé avant chaque mise à jour. Mises à jour → Restaurer ramène le système et ses programmes à ce point, avec un redémarrage. Vos données et vos réglages StrataOS ne sont jamais touchés. Sur un système installé depuis l'ISO StrataOS, les points de restauration sont des snapshots Btrfs du système ; sur un système LVM, des snapshots LVM ; ailleurs (l'image Raspberry Pi, par exemple), StrataOS garde les versions précédentes des paquets qu'il met à jour.

### Pourquoi mon NAS n'a-t-il pas encore installé le nouveau StrataOS ?

Les mises à jour automatiques installent une nouvelle version de StrataOS 7 jours après sa sortie (vous pouvez changer ce délai, ou rejoindre le groupe précoce, dans Mises à jour → Avancé), pour qu'un problème trouvé par les premiers NAS soit corrigé avant. Les correctifs de sécurité sont installés tout de suite. Mises à jour indique quelle version attend et à partir de quand elle sera installée ; « Mettre à jour StrataOS » l'installe tout de suite si vous préférez.

### Et si le serveur de mises à jour est en panne ?

Quand votre version de StrataOS a une **source de mises à jour de secours** (Mises à jour → Canal de mise à jour, réglages avancés), le NAS récupère les mêmes mises à jour sur un second serveur (Cloudsmith) jusqu'au retour du serveur principal. Rien à faire ; vous pouvez la désactiver à cet endroit.

### Combien consomme mon NAS ?

Panneau de configuration → Alimentation → **Rapport énergie** montre l'énergie consommée chaque mois et, une fois le prix du kWh saisi, ce qu'elle coûte. Sans capteur de puissance ni onduleur qui indique la charge, c'est une estimation d'après les disques ; saisissez la puissance mesurée avec un wattmètre de prise pour un chiffre plus juste. Pour consommer moins, laissez les disques durs se mettre en veille, ou programmez une mise en veille ou un arrêt la nuit : les applications pour téléphone et ordinateur peuvent réveiller le NAS (Wake-on-LAN).

### Les applications sont-elles aussi mises à jour ?

Les applications et les conteneurs se mettent à jour séparément de StrataOS. Toutes les 12 heures, StrataOS regarde si une image plus récente existe ; l'application ou le conteneur affiche alors **Mise à jour disponible**, et **Mettre à jour** (ou **Tout mettre à jour**) le recrée avec les mêmes réglages, en remettant la version précédente si la nouvelle ne démarre pas. Les mises à jour peuvent aussi suivre un planning (Tâches planifiées).

### Où sont les applications Android, les machines virtuelles macOS et la connexion ChatGPT ?

Ce sont des **fonctions expérimentales** : pas encore terminées, donc masquées par défaut. Un administrateur les active dans Paramètres → **Fonctions expérimentales** (la recherche la trouve) ; elles portent alors un badge *Expérimental*, tout comme Btrfs RAID 5/6. Elles peuvent changer ou cesser de fonctionner dans une version suivante. Un NAS qui utilisait déjà l'une d'elles avant la 0.27 les garde activées.

## Venir d'un autre NAS

### J'ai un Synology / QNAP / UGREEN. Comment déplacer mes fichiers ?

Gardez les deux NAS allumés et ouvrez **Migration** ici (dans le menu, dans la liste Premiers pas, et la recherche la retrouve avec « Synology », « QNAP » ou « UGREEN »). **Nouvel import** copie un dossier partagé de l'ancien NAS dans un dossier partagé ici, en SMB, NFS ou rsync, comme une tâche que vous pouvez suivre, annuler et répéter selon un planning. Rien n'est supprimé sur l'ancien NAS sauf si vous le demandez. La même page importe les listes d'utilisateurs et de dossiers partagés exportées en CSV (les mots de passe ne sont pas importés). Le [guide](GUIDE.fr.md) donne le parcours complet, avec où sont passés File Station, Synology Photos, Hyper Backup, Package Center et QuickConnect.

### Comment récupérer mes photos de Google Photos, avec leurs albums ?

Google ne laisse plus les autres applications lire toute une photothèque Google Photos : StrataOS passe donc par **Google Takeout**, l'export de Google. **Migration → Importer depuis un cloud → Google Photos** explique les étapes : exportez Google Photos en .zip sur takeout.google.com, mettez les parties sur le NAS (ou faites-les livrer par Google dans Dropbox et importez-les depuis là), puis lancez l'import. Les dates, les albums, les favoris, les descriptions et les lieux sont gardés ; rien n'est remplacé sur le NAS, les doublons sont ignorés, et un import arrêté reprend là où il s'était arrêté quand vous le relancez. Voir le [guide](GUIDE.fr.md).

### Pourquoi l'import Dropbox me demande-t-il de créer une « application Dropbox » ?

Dropbox ne laisse un autre programme entrer dans un compte qu'au travers d'une application enregistrée chez Dropbox. Créer la vôtre prend environ deux minutes sur dropbox.com/developers (l'assistant d'import liste les clics), ne coûte rien, reste privé et ne fait que lire vos fichiers : aucun mot de passe ne passe par le NAS, vous vous connectez sur dropbox.com et recollez le code qu'il affiche. Vous pouvez retirer l'accès à tout moment dans les réglages de votre compte Dropbox (Applications connectées).

### Je préfère les fenêtres (ou une page à la fois). Comment changer ?

Menu du compte → **Apparence** → **Changer de style** : **Bureau** (des fenêtres côte à côte, comme Synology DSM) ou **Simple** (une page à la fois). Le choix est gardé pour votre compte, sur tous vos navigateurs ; les téléphones restent en style simple.

### Où sont passés Hyper Backup, QuickConnect, Hybrid Backup Sync… ?

Aide → **Vous venez de Synology, QNAP, UGREEN ou TerraMaster** donne, pour chaque marque, le nom que vous connaissez et où est la même chose ici, avec un lien. Vous pouvez aussi taper le nom dans la recherche (Ctrl+K) : « Hyper Backup » ouvre Sauvegarde, « QuickConnect » l'Accès à distance, « TNAS.online » aussi.

### Le menu est court : où sont l'analyseur d'espace, le Moniteur, les réglages réseau ?

En mode simple, le menu a six rubriques. Stockage, Réseau, Sécurité, Mises à jour et Matériel sont dans **Réglages** ; l'analyseur d'espace et les doublons sont des onglets de **Stockage**, Migration un onglet de **Sauvegarde**, le Moniteur un onglet de **Matériel**. La recherche (Ctrl K) trouve chaque page et dit où elle se trouve.

### Une app du Centre d'applications est-elle faite par StrataOS ? Est-elle open source ?

Chaque carte dit d'où vient l'app : **Intégrée à StrataOS** (une partie du NAS), **Paquet** (un paquet Debian sur le système) ou **Docker** (un conteneur). Ses détails (clic sur son nom) expliquent ce que cela change pour les mises à jour et l'isolation, et donnent sa licence ; les apps à code fermé comme Plex et Emby portent un badge **Propriétaire**.

### Faut-il installer Jellyfin ou Plex en paquet ou en application ?

Suivez le conseil de la page (Centre d'applications → Apps StrataOS → Jellyfin ou Plex) : elle choisit le paquet du dépôt signé de l'éditeur partout où il en existe un pour votre NAS, car il demande moins de mémoire et utilise directement la carte graphique, et l'application (conteneur) sinon. Dans les deux cas StrataOS ne lui donne que vos dossiers de médias, en lecture seule, crée les bibliothèques et active le transcodage matériel. Une application installée avant peut **Passer au paquet** plus tard, en gardant bibliothèques, comptes et visionnages. Plex est propriétaire et demande un compte Plex (gratuit).

### Comment synchroniser un dossier du NAS avec mon téléphone ?

Installez **Syncthing** depuis Centre d'applications → Apps StrataOS → Syncthing, cochez les dossiers partagés à synchroniser, puis installez l'application Syncthing sur le téléphone, ajoutez-y le NAS avec l'identifiant d'appareil affiché sur la page (ou scannez son code QR) et acceptez le téléphone sur la page. Syncthing copie directement entre le NAS et le téléphone, sans nuage. Un Syncthing installé avant en application peut **Passer au paquet** en gardant son identifiant : les appareils associés ne remarquent rien.

### Le NAS peut-il être le serveur de messagerie de la famille ? Mon courrier arrivera-t-il ?

Oui : Centre d'applications → Apps StrataOS → **Serveur de messagerie** donne à chacun une adresse sur votre propre domaine, gardée sur le NAS, avec un filtre anti-spam et un webmail. Que le courrier arrive dépend plus de votre connexion Internet que du NAS : la plupart des connexions à domicile bloquent le port 25 et les grands services de messagerie se méfient des adresses de particuliers ; l'assistant propose donc d'envoyer par le serveur de votre fournisseur (relais), le choix fiable à domicile. Publiez les enregistrements DNS affichés par la page (MX, SPF, DKIM, DMARC) et vérifiez-les avec **Les vérifier** : sans eux, votre courrier finit en spam. Pour recevoir, le port 25 doit être redirigé vers le NAS sur votre box ; si votre fournisseur bloque aussi le port 25 entrant, un serveur de messagerie à domicile ne peut pas recevoir.

### Le courrier est-il sauvegardé ?

Le courrier est dans un dossier `.strata-mail` d'un volume, affiché sur la page Serveur de messagerie : ajoutez ce dossier à une tâche de sauvegarde. Les réglages, domaines et clés de signature DKIM sont dans la partie chiffrée de la sauvegarde de la configuration.

### Comment mettre une réponse d'absence ? Le filtre anti-spam peut-il apprendre ?

Chacun règle sa propre réponse d'absence dans **Mon courrier** (menu du compte, ou la page Moi sur téléphone) : un message, et si vous voulez le premier et le dernier jour ; elle démarre et s'arrête toute seule. Les administrateurs ne peuvent ni la voir ni la modifier. Pour éduquer le filtre anti-spam, déplacez un message dans le dossier **Indésirables** (c'est un spam) ou hors de celui-ci (ce n'en est pas un), depuis n'importe quelle application de messagerie ou le webmail.

### Le volume du courrier est plein : puis-je déplacer le courrier ?

Oui : Serveur de messagerie → Sauvegarder le courrier → **Déplacer le courrier vers un autre volume**. Le serveur s'arrête pendant la copie, chaque fichier est vérifié, puis il redémarre sur le nouveau volume. L'ancienne copie reste jusqu'à ce que vous la supprimiez depuis la même carte.

### Puis-je mettre les disques de mon ancien NAS dans celui-ci ?

Pas pour les lire tels quels : chaque marque organise ses disques à sa façon. Copiez par le réseau (Migration, ci-dessus) ou via un disque USB, puis réutilisez les anciens disques ici une fois la copie vérifiée — ils seront effacés quand vous créerez un stockage dessus.

## Accès à distance

### Comment joindre mon NAS depuis l'extérieur ?

Le plus simple : la carte **Accès** de la Vue d'ensemble ouvre un assistant qui choisit la méthode pour vous, la configure, la teste et affiche à la fin un QR code à scanner avec votre téléphone. Les méthodes, du plus sûr au plus exposé :

1. **VPN WireGuard** (Accès à distance) : un port UDP redirigé sur votre box, puis chaque appareil se connecte comme s'il était à la maison. Activez le DNS dynamique si votre adresse publique change.
2. **Tailscale** : aucun port à ouvrir ; connectez-vous avec le même compte sur le NAS et sur vos appareils.
3. **Cloudflare Tunnel** : publie les services web choisis sous votre domaine, sans ouvrir de port.
4. **Domaines des applications** : ports 80 et 443 redirigés, chaque application sous son propre nom avec un certificat Let's Encrypt.

### Dois-je ouvrir le port 7070 sur ma box ?

Évitez-le. Utilisez plutôt le VPN ou Tailscale. Si vous devez publier l'interface web, activez le HTTPS, la double authentification et le blocage d'adresses.

## Raspberry Pi

### Quels modèles de Raspberry Pi fonctionnent ?

Les Raspberry Pi 5, 500, CM5, 4, 400 et CM4 gèrent le partage de fichiers, les sauvegardes et les applications Docker ; 4 Go de mémoire ou plus sont recommandés. Les Raspberry Pi 3 B et 3 B+ conviennent au partage de fichiers simple et aux sauvegardes, mais avec 1 Go de mémoire et l'USB 2.0, ils ne sont pas adaptés aux applications Docker, à ZFS ni aux machines virtuelles.

### Qu'est-ce qui change sur un Raspberry Pi ?

L'image est une Debian 13 avec le noyau et le firmware Raspberry Pi. Docker n'est pas préinstallé (App Center → **Installer Docker**), et la cible iSCSI n'est pas disponible car le noyau Raspberry Pi ne l'inclut pas. La [page matériel](HARDWARE.md) donne des conseils sur l'alimentation, les SSD NVMe du Pi 5 et les pages mémoire de 16 Ko.

## Téléphones et ordinateurs

### J'utilise StrataOS Sync de la 0.10. Que se passe-t-il avec la nouvelle application pour ordinateur ?

La nouvelle application StrataOS pour ordinateur la remplace et garde le même dossier de réglages : vos dossiers synchronisés, vos réglages et l'appairage sont repris à son premier lancement. Elle désactive aussi le démarrage de l'ancienne application à l'ouverture de session. Sous Linux, le nouveau `.deb` remplace le paquet `strataos-sync`. Sous Windows et macOS, l'ancienne application reste installée à côté de la nouvelle : quittez-la et désinstallez-la (Windows : Paramètres → Applications ; macOS : mettez-la à la corbeille). Ne laissez pas les deux tourner en même temps.

### Faut-il les services Google pour l'application Android ?

Non. L'application est un APK de la page des versions et se met à jour toute seule depuis les versions signées publiées sur GitHub ; les notifications instantanées passent par UnifiedPush (par exemple l'application ntfy), sinon l'application interroge le NAS toutes les 15 minutes.

### Que veut dire le nombre sur l'icône de l'app ?

Combien de choses sont à regarder sur le NAS : le même nombre que « 2 choses à regarder » dans la Vue d'ensemble. L'info-bulle de l'icône de l'application de bureau et la notification de l'application Android (appui long sur l'icône) ajoutent l'espace libre, l'état du RAID et la dernière sauvegarde. Voir [le nombre sur l'icône de l'app](GUIDE.fr.md#le-nombre-sur-licône-de-lapp).

### Comment ouvrir un dossier partagé sur mon ordinateur ?

Dossiers partagés → **Ouvrir sur mon ordinateur** (aussi dans Fichiers et sur la page d'accueil) : l'adresse du dossier s'affiche (`\\nas\Photos` sous Windows, `smb://nas/Photos` sur Mac ou Linux), avec un bouton Copier et les étapes pour votre système. Si le nom du NAS ne marche pas, utilisez l'adresse IP indiquée sous *Si cela ne fonctionne pas*.

### Comment donner à quelqu'un un accès en lecture seule à un seul dossier dans un dossier partagé ?

Dans Fichiers, clic droit sur le dossier → **Propriétés** → **Droits**. Sous **Qui peut ouvrir ce dossier**, ajoutez la personne (ou un groupe) et choisissez **Lecture seule**, puis ce qui arrive à ce qu'il contient déjà : **Fusionner** (recommandé) ou **Écraser** (exactement ces droits partout à l'intérieur), et **Enregistrer les droits**. Cela vaut de la même façon par le réseau (SMB), en SFTP, en WebDAV et dans Fichiers. Pour vérifier, ouvrez Panneau de configuration → Utilisateurs et groupes → **Vue des droits**. Voir [la section 6 du guide](GUIDE.fr.md#6-accéder-aux-fichiers).

### Puis-je chercher sur le NAS depuis le Finder de mon Mac (Spotlight) ?

Oui. Ouvrez un dossier partagé du NAS dans le Finder et tapez dans son champ de recherche : les fichiers apparaissent par leur nom et par les mots qu'ils contiennent (texte, Office, PDF… une fois indexés). Vous ne voyez que les fichiers que votre compte a le droit d'ouvrir. Rien à installer sur le Mac ni sur le NAS ; un administrateur peut la désactiver dans Paramètres → Avancé → Partage de fichiers (SMB). Depuis l'interface web, la recherche en haut (Ctrl+K) trouve les mêmes fichiers et aussi ce que vous rangez dans les applications (notes, recettes, papiers…).

### J'ai supprimé un fichier dans Fichiers. Où est-il ?

Dans la corbeille de son dossier partagé : **Corbeille** dans Fichiers, depuis n'importe quel dossier de ce partage. Il y reste jusqu'à ce qu'il soit restauré ou supprimé depuis la corbeille. Seul un dossier sans corbeille supprime pour de bon, et il demande d'abord.

### Nous sommes deux à modifier le même fichier. Comment éviter de s'écraser ?

Verrouillez-le : dans Fichiers, clic droit sur le fichier → **Verrouiller…**. Les autres voient alors « Verrouillé par Alice depuis 10:02 » et ne peuvent plus le modifier, le déplacer ni le supprimer depuis Fichiers, les lecteurs réseau (WebDAV) ou l'application de bureau (il passe en lecture seule sur leur ordinateur) jusqu'à ce que vous le déverrouilliez, ou qu'il se déverrouille tout seul. Les logiciels de bureautique qui ouvrent le fichier sur un lecteur réseau le verrouillent d'eux-mêmes (et gardent le verrou si le NAS redémarre). Dans l'application de bureau, sélectionnez le fichier dans Fichiers → **Verrouiller…**, ou faites un clic droit dessus dans un dossier synchronisé → **Verrouiller ou déverrouiller sur le NAS**. En SMB, Windows empêche déjà deux personnes d'écrire en même temps, et Fichiers montre qui a le fichier ouvert. Un administrateur peut lever un verrou oublié ([section 6 du guide](GUIDE.fr.md#6-accéder-aux-fichiers)).

### Peut-on marquer des fichiers avec des couleurs, comme « À vérifier » ?

Oui, avec les **étiquettes** : sélectionnez des fichiers dans Fichiers → **Étiquettes**. Elles sont partagées par tous ceux qui peuvent ouvrir le dossier partagé, et le filtre au-dessus de la liste n'affiche que les fichiers qui portent une étiquette, dans le dossier ou dans tous ses sous-dossiers. La recherche en haut (Ctrl+K) les trouve aussi par leur étiquette.

### Si je partage un album avec ma famille, voit-elle toutes mes photos ?

Non. Elle ne voit que les photos de cet album, et seulement tant que la personne qui a ajouté chacune peut encore l'ouvrir. Vos autres photos et dossiers lui restent fermés. Retirez quelqu'un de l'album (**Partager avec la famille**) et il disparaît de ses Photos.

### Les autres peuvent-ils voir mes photos favorites ?

Non. Le cœur de Photos et de Vidéos marque un favori pour votre compte seulement : il est gardé sur le NAS (il vous suit donc sur chaque ordinateur et téléphone, l'application Android comprise), les autres comptes — administrateurs compris — ne voient jamais vos favoris dans leurs Photos, et vous ne pouvez marquer que les photos et vidéos que vous pouvez ouvrir vous-même. Voir le guide, section 7.

### J'ai oublié mon mot de passe principal Bitwarden. Le NAS peut-il me le redonner ?

Non. Le coffre de mots de passe familial (Mots de passe, [guide section 14](GUIDE.fr.md#14-applications)) est chiffré par les applications Bitwarden avec votre mot de passe principal, qui n'arrive jamais sur le NAS : ni le NAS ni un administrateur ne peuvent le retrouver ni lire vos mots de passe. Un administrateur peut seulement supprimer votre compte dans la page d'administration de Vaultwarden pour que vous repartiez d'un coffre neuf, vide. Notez le mot de passe principal sur papier et gardez-le à la maison.

### La famille peut-elle partager une liste de courses qui se met à jour en direct ?

Oui : ouvrez **Listes**, créez une liste de courses et partagez-la avec des personnes ou un groupe. Quand quelqu'un coche un article au magasin, les autres le voient aussitôt. Les tâches de la maison (« sortir les poubelles chaque mardi ») peuvent avoir une personne qui s'en charge et un rappel sur son téléphone ou son navigateur. Voir le guide, « Listes et tâches de la maison ».

### Mon journal est-il privé ? Qui voit les photos d'un souvenir ?

Un souvenir du Journal est privé tant que vous ne le partagez pas avec des personnes ou des groupes du NAS ; ils peuvent le lire, pas le modifier. Ses photos restent dans Photos et ne s'affichent que tant que vous pouvez vous-même les ouvrir : personne n'entre dans vos dossiers par un souvenir. Voir le [guide](GUIDE.fr.md), chapitre Photos.

### Puis-je donner à la personne qui garde mon chat ou mon chien ce dont elle a besoin ?

Oui : dans **Animaux**, ouvrez votre animal, puis **Fiche de garde**. Écrivez vos consignes et qui appeler, puis créez un lien invité (valable de 3 à 90 jours) et envoyez-le, ou imprimez la fiche. La personne voit l'alimentation, les traitements, le vétérinaire et les consignes sans compte ; le reste du carnet reste privé. Voir le guide, « Animaux ».

### Pourquoi StrataOS ne suit-il pas tout seul mon colis La Poste, DHL ou UPS ?

Ces transporteurs ne laissent lire leur suivi par des programmes qu'avec un compte professionnel et une clé, et leurs pages web ne sont pas faites pour être lues par des programmes. StrataOS ne suit tout seul que les transporteurs qui offrent un service de suivi public sans compte (Chronopost aujourd'hui). Pour les autres, l'application Suivi des colis garde un bouton vers la page de suivi du transporteur et un état que vous indiquez en un clic.

### StrataOS peut-il me rappeler d'arroser les plantes ?

Oui : ouvrez **Plantes et jardin**, ajoutez vos plantes avec une photo et la fréquence d'arrosage. Le jour venu, une notification le matin liste les plantes à arroser, à nourrir ou à rempoter, sur les téléphones et navigateurs où les notifications sont activées ; partagez une plante avec la famille pour qu'elle s'en occupe aussi. L'onglet *Potager* dit quoi semer, planter et récolter chaque mois. Voir le guide, « Plantes et jardin ».

### Puis-je reprendre mon arbre de Geneanet, Heredis ou d'un autre logiciel ?

Oui : enregistrez-le là-bas en fichier GEDCOM (.ged), puis dans **Arbre généalogique** cliquez sur **Importer (GEDCOM)**. Personnes, dates, lieux, notes et familles arrivent dans un nouvel arbre privé ; les sources et les photos du fichier sont laissées de côté (ajoutez les photos depuis Photos). **Exporter** refait un fichier .ged ; choisissez **Pour partager** pour masquer les personnes peut-être encore en vie avant de le donner à quelqu'un. Voir le [guide](GUIDE.fr.md), « Arbre généalogique ».

## Applications Docker

### Faut-il connaître Docker ?

Non. L'App Center installe des applications prêtes à l'emploi (Jellyfin, Nextcloud, Immich, Home Assistant…) en un clic, avec un formulaire pour leurs dossiers et leurs ports. **Mes apps** les liste, avec un bouton Ouvrir.

### Puis-je lancer mes propres conteneurs ?

Oui : **Ajouter une app personnalisée** à partir de votre propre fichier compose, ou ajoutez une pile Compose existante à Mes apps. N'utilisez que des fichiers compose de confiance : les conteneurs ont les droits que vous leur donnez.

### Puis-je importer une stack depuis Git, convertir une commande docker run ou reprendre des stacks faites avec Portainer ?

Oui, en mode avancé : Docker → Stacks → **Nouvelle stack** importe un fichier compose depuis une adresse ou un dépôt Git public (éventuellement récupéré à nouveau selon un planning ou par un webhook), convertit une commande `docker run`, adopte les projets compose lancés en ligne de commande ou avec Portainer, ou restaure une sauvegarde de stack. Chaque stack a une page avec ses services, ses journaux, l'historique de son fichier compose (avec retour arrière), des options de déploiement et des mises à jour automatiques. Détails dans le [guide](GUIDE.fr.md#stacks-et-conteneurs-docker-mode-avancé).

### Comment sauvegarder une stack Docker avec ses données ?

Ajoutez-la à une tâche de sauvegarde (page Sauvegarde → « Stacks Docker ») : le fichier compose, le `.env`, ses volumes nommés et ses dossiers d'appli sont copiés, et Nouvelle stack → **Restaurer une sauvegarde** la remet. Vos dossiers partagés sont sauvegardés en tant que partages, pas avec la stack.

### L'App Center propose MinIO, et les Services de fichiers ont un service S3. Lequel choisir ?

Le **service S3 intégré** (Services de fichiers → S3) présente vos dossiers partagés existants comme des buckets : ce que vous envoyez en S3 est un fichier ordinaire, que vous voyez aussi dans Fichiers et en SMB, et l'accès suit les comptes du NAS et les droits des dossiers partagés (chaque utilisateur crée ses clés d'accès depuis le menu du compte). Prenez-le pour un logiciel de sauvegarde, rclone ou des scripts qui doivent écrire dans vos dossiers partagés. **MinIO** est un stockage objet à part, avec son propre dossier de stockage, ses utilisateurs, ses buckets et sa console : prenez-le quand une application a besoin d'un vrai serveur S3 à elle (versions, verrouillage d'objets), ce que le service intégré n'offre pas.

### Où les applications gardent-elles leurs données ?

Dans les dossiers indiqués dans le formulaire d'installation (par exemple `/srv/strata/apps/<application>` pour les réglages, et vos dossiers de médias pour le contenu). Gardez-les sur un volume sauvegardé.

### Puis-je déplacer les apps et les données de Docker vers un autre volume ?

Oui : Docker → Paramètres → **Déplacer vers un autre volume** (ou Centre d'applications → réglages → **Déplacer les apps vers un autre volume**). La fenêtre indique la place qu'il faut, celle que le volume a, et combien de temps les apps s'arrêtent. Tout est copié et vérifié avant la bascule, et remis comme avant si quelque chose échoue. L'ancienne copie reste jusqu'à ce que vous la supprimiez (votre mot de passe est redemandé) : vérifiez d'abord vos apps. Vos dossiers partagés et vos médias ne bougent pas. Pour ramener les données de Docker sur le disque système (par exemple avant de retirer leur volume), choisissez **Disque système** dans la même fenêtre : la place y est vérifiée d'abord, et la fenêtre rappelle que le disque système est souvent petit.

### Comment ajouter un autre magasin d'applications (CasaOS, ZimaOS, Portainer) ?

Centre d'applications → **Catalogues communautaires** → ajouter, et collez l'adresse que donne le magasin, telle quelle : la page GitHub d'un magasin CasaOS ou son `.zip`, le `store.json` d'un magasin ZimaOS, le `templates.json` d'une liste Portainer. Laissez la **clé publique** vide : ces magasins ne sont pas signés. Ou cliquez sur un des magasins suggérés, vérifiés avec cette version. StrataOS affiche le nombre d'apps du magasin et garde exactement cette version (son empreinte) ; quand le magasin change, la nouvelle version attend votre accord. Détails dans le [guide](GUIDE.fr.md#14-applications).

### Pourquoi certaines apps d'un magasin sont-elles refusées ?

StrataOS vérifie chaque app d'un magasin avant qu'elle puisse être installée, et écarte celles qui demandent quelque chose qu'il n'autorise pas ou ne peut pas vérifier. La fenêtre les regroupe par raison, par exemple : piles Docker Swarm (elles demandent plusieurs serveurs), apps construites à partir du code source sur le NAS (seules les images prêtes à l'emploi sont autorisées), apps qui demandent une carte graphique NVIDIA (pas encore prises en charge pour les apps des magasins), apps qui lisent des fichiers à côté de leur fichier compose, ou réglages que le magasin ne décrit pas. Les autres apps du magasin fonctionnent normalement. Les apps qui demandent beaucoup de droits (mode privilégié, socket Docker, dossiers hors de `/srv/strata`) ne sont pas refusées : vous approuvez chacun de ces droits à l'installation.

## Applications de la famille

### Pourquoi ne puis-je pas désinstaller Fichiers ?

Fichiers, le Gestionnaire de stockage, le Panneau de configuration, Sauvegarde, le Gestionnaire des tâches, les Journaux, l'Aide et le Centre d'applications lui-même sont le cœur de StrataOS : le NAS ne peut pas fonctionner sans eux. Le Centre d'applications les montre donc dans **Installé** et **Système**, avec **Intégré** et seulement un bouton **Ouvrir**. Tout le reste de ce que propose StrataOS (Photos, Vidéos, Agenda, Notes, Budget, Recettes…) est une app que vous pouvez installer, désactiver ou désinstaller dans le Centre d'applications.

### Désactiver ou désinstaller : quelle différence ?

**Désactiver** (le bouton « … » d'une app installée) garde l'app et tout son contenu : elle sort des menus des utilisateurs, ses rappels et son travail en arrière-plan s'arrêtent, et **Activer** la remet aussitôt. **Désinstaller** la retire pour tout le monde, administrateurs compris : elle quitte tous les menus, bureaux et widgets, et ses pages répondent « app non installée ». Ses données sont gardées, sauf si vous cochez **Supprimer aussi ses données** (votre mot de passe est redemandé) ; la réinstaller retrouve ce que vous avez gardé. Désinstaller Photos, Vidéos, Musique ou Téléchargements ne supprime jamais les fichiers de vos dossiers partagés.

### J'ai mis à jour et toutes les apps sont encore là. Sur le NAS neuf d'un ami, il y en a moins.

Un NAS mis à jour garde toutes ses apps (une app que vous aviez désactivée reste désactivée). Un NAS neuf commence avec quelques apps du quotidien (Photos, Albums de famille, Vidéos, Musique, Agenda, Notes, Listes) ; les autres attendent dans le Centre d'applications, et **Recommandées pour commencer** installe les plus courantes en un clic.

### Une recette importée d'un site peut-elle être partagée ?

Oui : une recette importée est à vous et privée, comme celle que vous écrivez. Partagez-la depuis la recette (le bouton de partage) avec des personnes ou un groupe du NAS. Elle reste sur votre NAS : le site n'est lu qu'une fois, au moment de l'import.

### La babysitter peut-elle utiliser le NAS avec son passe invité ?

Non. Un passe invité n'ouvre qu'une page : le Wi-Fi, les consignes et les contacts que vous avez choisis, jusqu'à sa fin. Ce n'est pas un compte : il ne donne accès ni aux fichiers, ni aux photos, ni aux réglages du NAS. Si vous donnez le point d'accès du NAS, mettez-le en mode invité (Réseau → Wi-Fi) pour que ses utilisateurs n'aient accès qu'à Internet.

### Pourquoi le téléphone d'un invité n'ouvre-t-il pas le lien ou le code QR donné ?

Le plus souvent, le téléphone n'est pas sur votre Wi-Fi : si le NAS n'a pas d'adresse Internet, les liens ne s'ouvrent que chez vous (la fenêtre qui montre le code le dit). Rejoignez d'abord le Wi-Fi, puis ouvrez la page. Pour que les liens marchent partout, un administrateur peut régler l'**Accès à distance**. Un téléphone sur le point d'accès du NAS en mode invité n'ouvre pas la page non plus : il n'a qu'Internet.

### Pourquoi un site que je suis dans Actualités n'affiche que des titres ?

Certains sites ne mettent que le titre, ou quelques lignes, dans leur flux d'actualités, pour attirer les lecteurs sur leurs pages. **Ouvrir sur le site** (ou « Lire tout l'article sur le site ») ouvre l'article complet. Si un flux affiche un panneau d'avertissement, le NAS n'a pas pu le récupérer la dernière fois : le ⋮ du flux en donne la raison, et le NAS réessaie tout seul.

### Pourquoi quelqu'un ne voit-il que le nom d'un repas dans le planning partagé ?

Partager un planning des repas ne partage pas ses recettes. Quand un repas est une recette que cette personne ne peut pas lire, elle voit son nom mais pas la recette, et ses ingrédients ne sont pas comptés dans sa liste de courses. Partagez la recette avec elle (ou avec le groupe de la famille) depuis l'application Recettes.

### Les sous-titres automatiques vont-ils ralentir mon NAS ?

Non. Les sous-titres et transcriptions faits en arrière-plan (Paramètres → Général → Transcription de la parole) sont traités un fichier à la fois, en priorité minimale, et seulement quand le NAS est au repos : le travail se met en pause pendant qu'on regarde un film converti, pendant une sauvegarde ou une autre tâche, quand le processeur est occupé et tant que le NAS est sur batterie, puis reprend là où il s'était arrêté. Tout reste sur le NAS : aucun son n'est envoyé sur Internet. En mode avancé, vous pouvez aussi le limiter aux heures de nuit et à un nombre de fils de calcul.

## Box TV

### Pourquoi Netflix ne passe-t-il pas en 4K (ni en HD) sur la TV du NAS ?

Netflix, Prime Video, Disney+ et les autres services payants protègent leurs vidéos avec le module **Widevine** de Google. StrataOS le télécharge chez Google quand vous activez la **vidéo protégée** (Paramètres → Général → Sortie HDMI (TV)). Sous Linux, ces services ne donnent à un navigateur que leur niveau de protection le plus bas : ils passent donc en **720p au maximum**, parfois moins, jamais en 4K ni en HDR. C'est un choix de ces services, pas une chose que StrataOS peut changer. Sans Widevine ils ne passent pas du tout, et les cartes arm64 autres que le Raspberry Pi n'ont pas de Widevine. YouTube, Twitch, les chaînes de TV, Kodi et vos propres films (Médias) ne sont pas limités.

### Ai-je besoin de Widevine ?

Seulement pour les services de streaming payants ci-dessus. Activez-le dans Paramètres → Général → Sortie HDMI (TV) → **Activer la vidéo protégée** : il est téléchargé chez Google sur le NAS (vérifié par la taille et le SHA-256 qu'annonce Google) et vérifié chaque semaine pour une version plus récente.

### Puis-je installer Kodi, VLC, Moonlight ou Spotify sur la TV du NAS ?

Oui, depuis Flathub : Paramètres → Général → **Applications de Flathub**. Installez une fois le composant, puis les applications voulues (ou depuis la TV : **Ajouter des applications**, *Applications de Flathub*). Chaque application et chaque mise à jour est vérifiée avec la clé de signature de Flathub, les applications se mettent à jour d'elles-mêmes chaque jour, et chacune dit ce à quoi elle peut accéder avant l'installation. Les applications au code fermé sont marquées *Propriétaire*. En mode simple, seule la liste de StrataOS peut être installée ; le mode avancé peut chercher dans tout Flathub. Les applications serveur (Jellyfin, Nextcloud…) restent dans le Centre d'applications.

### J'ai branché un téléviseur au NAS : que dois-je régler ?

Presque rien. Le NAS reconnaît le téléviseur, choisit la bonne image et trouve la télécommande (celle du téléviseur par HDMI-CEC, une télécommande infrarouge, USB ou Bluetooth, une manette). Il prévient les administrateurs ; dans Réglages → Général → **Sortie HDMI (TV)**, appuyez sur **Activer le mode TV** et choisissez de qui le téléviseur montre les films, photos et musiques. Une télécommande ou une manette Bluetooth s'appaire depuis le téléviseur lui-même (**Télécommandes et manettes**).

### Mes enfants peuvent-ils utiliser la TV du NAS seuls ?

Oui : ajoutez des **profils de la famille** (Paramètres → Général → Profils de la famille sur la télé). Un profil enfant ne montre que les films et séries classés pour son âge et les applications que vous avez choisies, n'a pas de boutique d'applications et peut avoir un temps d'écran par jour. Protégez les profils adultes par un code à 4 chiffres pour qu'un enfant ne puisse pas les ouvrir.

### Puis-je afficher la journée de la famille sur la télé ou sur une tablette dans la cuisine ?

Oui : le **Tableau de bord familial** affiche l'heure, la météo, l'agenda du jour, la liste de courses et les tâches du jour, un diaporama des albums de famille et si tout va bien avec le NAS. Sur la télé, choisissez-le dans le menu ; pour une tablette murale, ouvrez la page Tableau de bord familial, cliquez sur **Tablette murale** et ouvrez sur la tablette le lien créé. Le lien n'ouvre que le tableau de bord, et seulement ce que votre compte peut voir ; retirez-le depuis la même page si la tablette est perdue.

### La détection des personnes et des véhicules envoie-t-elle les images de mes caméras quelque part ?

Non. Le modèle tourne sur le NAS lui-même, dans un processus isolé ; il dit seulement « personne », « voiture », « chien »… et où ils sont dans l'image. Les photos ne vont que là où vont vos notifications (e-mail, téléphone…), comme avant.

### La reconnaissance des visages des caméras envoie-t-elle des visages quelque part, ou apprend-elle toute seule ?

Non. Elle est coupée tant qu'un administrateur ne l'active pas, puis seulement pour les caméras choisies, et tourne sur le NAS. Elle ne connaît que les personnes que vous nommez ; les visages restent sur le NAS (pas dans les sauvegardes) et ne servent qu'aux alertes des caméras, jamais à Photos ni à la recherche. La couper pour une caméra supprime les visages appris par celle-ci, la couper dans Surveillance → Détection et alertes les supprime tous. Un nom que vous donnez peut apparaître dans vos notifications (« Alice devant la caméra Porte »).

### Comment être prévenu de « quelqu'un à la porte » seulement la nuit ?

Surveillance → **Détection et alertes** → **Ajouter une règle** (ou **Quelqu'un à la porte la nuit**) : les personnes, la caméra de la porte, une zone dessinée autour de la porte, de 22:00 à 07:00. Dès qu'une caméra a une règle, elle ne vous prévient que si une règle correspond ; les autres événements restent sur sa frise.

### L'app Musique n'affiche aucune chanson, ou les nomme d'après leurs fichiers. Pourquoi ?

Musique lit le dossier partagé nommé **Musique** (ou les dossiers choisis par un administrateur dans ses réglages ⚙), et chaque compte ne voit que les chansons des dossiers qu'il peut ouvrir dans Fichiers : vérifiez que le dossier existe et que le compte y a accès. Les nouvelles chansons apparaissent en quelques heures, ou tout de suite avec **Analyser la bibliothèque maintenant**. Sans les outils multimédia, les titres viennent des noms de fichiers et de dossiers (« Artiste/Album/01 - Titre.mp3 ») : installez-les depuis ces mêmes réglages pour lire les vrais titres et pochettes.

### Puis-je imprimer mon arbre sur plusieurs générations ?

Oui. Dans **Arbre généalogique**, ouvrez l'arbre puis l'onglet **Générations** : choisissez combien de générations au-dessus et en dessous, puis **Imprimer**. Choisissez A4 ou A3, paysage ou portrait ; « Enregistrer au format PDF » dans la fenêtre d'impression crée un fichier. Gardez **Pour partager (conseillé)** coché pour un arbre donné à d'autres : les personnes peut-être encore en vie n'y montrent que leur nom de famille.

### La musique s'arrête-t-elle quand j'ouvre une autre page ?

Non. Dès qu'une chanson joue, un petit lecteur reste en bas de chaque page (en mode bureau, dans la barre des tâches) jusqu'à ce que vous appuyiez sur **×**. Sur un téléphone, l'écran de verrouillage le pilote aussi ; une vidéo qui démarre avec du son le met en pause.

## Sécurité

### Comment protéger le NAS ?

- Un compte par personne, des administrateurs avec la double authentification (application d'authentification, clé d'accès ou clé de sécurité). Paramètres → Double authentification pour les administrateurs peut l'exiger.
- Le **conseiller de sécurité** (Panneau de configuration → Conseiller de sécurité), qui note les réglages et corrige d'un clic ceux qui sont sans risque.
- Les notifications activées, pour être prévenu d'un disque défaillant ou d'une attaque bloquée.
- Des snapshots sur Btrfs ou ZFS, verrouillés pour les mettre à l'abri des rançongiciels, et des sauvegardes hors du NAS.
- La protection contre les rançongiciels avec les fichiers pièges, l'antivirus et le blocage d'adresses (pages Antivirus et Blocage d'adresses).
- Des mises à jour installées régulièrement.

### Le NAS peut-il limiter le temps d'Internet de mes enfants ?

Oui, pour les appareils connectés au point d'accès WiFi du NAS : le **Contrôle parental** règle des plages de coucher, un bouton pause et un filtre famille par appareil. Le NAS n'est pas votre box Internet : un appareil sur le WiFi de la box, en données mobiles ou derrière un VPN est hors de sa portée ; voir le guide (Alimentation, matériel et réseau) pour le détail et les limites.

### Pourquoi ma clé de sécurité ou ma clé d'accès ne fonctionne-t-elle pas ?

Les navigateurs n'acceptent les clés de sécurité et les clés d'accès que sur une page sécurisée : ouvrez le NAS **par son nom, en HTTPS**, avec un certificat accepté par le navigateur (par exemple `https://strataos.local:7443` ou votre propre domaine), pas en `http://` ni par son adresse IP. Une clé ne fonctionne aussi que sur le nom avec lequel elle a été enregistrée. La page de connexion indique quand c'est l'adresse qui pose problème. Enregistrez deux clés et gardez en lieu sûr les codes de récupération que StrataOS vous donne.

### Peut-on se connecter avec les comptes de l'entreprise ou de la maison (OpenID Connect) ?

Oui. Paramètres → **Connexion avec un fournisseur d'identité** ajoute un fournisseur OpenID Connect (Authentik, Keycloak, Authelia, Google Workspace, Microsoft Entra ID…) : un bouton « Se connecter avec … » apparaît sur la page de connexion. StrataOS peut créer les comptes à la première connexion, donner le rôle d'administrateur à un groupe, faire correspondre les groupes et faire confiance au second facteur du fournisseur. La connexion locale par mot de passe reste toujours possible, pour qu'un administrateur puisse entrer quand le fournisseur est en panne. Les comptes créés ainsi n'ont pas de mot de passe tant que leur propriétaire n'en a pas choisi un, ce qui est nécessaire pour SMB et les applications. Les annuaires Active Directory et LDAP se règlent dans Paramètres → Domaine / LDAP.

### Comment donner un compte à quelqu'un sans taper son mot de passe à sa place ?

Envoyez-lui un lien d'invitation : Utilisateurs et groupes → **Ajouter** → **Inviter avec un lien**. La personne choisit elle-même son identifiant et son mot de passe ; vous choisissez combien de temps le lien fonctionne, pour combien de comptes, leurs groupes, et si vous approuvez vous-même chaque compte (vous recevez alors une notification et répondez dans l'onglet **Invitations**). Le lien n'est affiché qu'une fois et peut être révoqué à tout moment. Depuis l'extérieur de chez vous, il ne fonctionne que si l'accès à distance est configuré.

### Puis-je exiger des mots de passe plus solides, ou les faire changer de temps en temps ?

Oui, dans Utilisateurs et groupes → **Avancé** : une longueur minimale, le refus des mots de passe courants et de ceux qui contiennent l'identifiant, un mélange de sortes de caractères, et une expiration facultative. Les règles ne s'appliquent qu'aux nouveaux mots de passe : personne n'est bloqué quand vous les activez. L'expiration est désactivée par défaut, car changer souvent de mot de passe ne le rend pas plus sûr ; un mot de passe long qui ne sert nulle part ailleurs, si. Quand un nouveau mot de passe est demandé, la personne le change d'abord sur l'interface web : jusque-là, une nouvelle application de téléphone ou d'ordinateur ne peut pas être associée, mais les applications déjà associées et les dossiers partagés continuent de fonctionner.

### StrataOS envoie-t-il des données quelque part ?

StrataOS n'a pas de télémétrie. Il contacte son dépôt de mises à jour et les miroirs Debian, les registres Docker des applications que vous installez, et les services que vous configurez (notifications, stockage cloud, accès à distance, Let's Encrypt). L'accès à distance consulte votre adresse publique auprès d'un service public, et votre navigateur charge les icônes de l'App Center depuis un CDN public.

### Un administrateur peut-il lire mon coffre d'urgence ?

Pas dans l'interface : le coffre d'urgence n'a pas de vue administrateur, et il est chiffré sur le NAS. Un administrateur peut seulement désactiver l'application (les coffres sont gardés). Quelqu'un qui a le contrôle total du système du NAS (root) pourrait, en théorie, lire la clé dont le NAS se sert pour ouvrir les coffres tout seul à la fin d'un délai : choisissez des administrateurs de confiance, comme pour le reste de vos fichiers.

### J'ai trouvé une faille de sécurité.

N'ouvrez pas de ticket public : signalez-la en privé (voir [Contribuer et sécurité](../SECURITY.md)).

## Assistant (IA)

### Puis-je connecter l'assistant avec mon compte Mistral, DeepSeek, Kimi ou Claude ?

Non : aucun d'eux ne propose de connexion qu'une application sur votre propre NAS puisse utiliser avec votre compte, donc StrataOS utilise une clé d'API. Paramètres → **Assistant (IA)** → *Ajouter un fournisseur en un clic* : choisissez le fournisseur, ouvrez *Où obtenir une clé ?*, créez une clé, collez-la et cliquez sur **Tester la clé**. Si elle est refusée, le message dit pourquoi (clé incomplète ou expirée, plus de crédit…). L'API est souvent payée à part d'un abonnement de chat. Seul un compte ChatGPT peut être connecté, et seulement à titre expérimental (voir le [guide d'utilisation](GUIDE.fr.md)).

## Signaler un bug

### Comment signaler un bug ?

Ouvrez un ticket sur GitHub avec le formulaire **Bug report**. Indiquez la version de StrataOS (page Mises à jour), comment elle a été installée (ISO, image Raspberry Pi ou paquet), ce que vous avez fait et ce qui s'est passé. Les journaux du service aident beaucoup : `journalctl -u strata -n 200` sur le NAS.

### StrataOS fonctionne sur mon matériel. Dois-je vous le dire ?

Oui, s'il vous plaît : un [rapport matériel](https://github.com/Nathplay15/StrataOS/issues/new?template=hardware_report.yml) indique aux autres ce qui fonctionne, même quand tout fonctionne.
