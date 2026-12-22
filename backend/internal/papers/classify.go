package papers

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/runes"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"
)

// Categories are the kinds of papers, in the order the app shows them.
// "other" holds what no rule recognizes.
var Categories = []string{"bills", "taxes", "id", "insurance", "health", "bank", "house", "car", "work", "school", "other"}

// ValidCategory tells whether c is one of Categories.
func ValidCategory(c string) bool { return slices.Contains(Categories, c) }

// rules are the words that point to a category, folded (lower case, no
// accents), in French and English first, with the common words of the other
// languages of the interface. A word worth 2 is almost proof on its own
// ("passeport"), a word worth 1 a hint ("montant").
var rules = map[string]map[string]int{
	"bills": {
		"facture": 2, "invoice": 2, "rechnung": 2, "factura": 2, "fattura": 2, "factuur": 2, "fatura": 2,
		"montant ttc": 2, "total ttc": 2, "montant a payer": 2, "amount due": 2, "a payer avant": 2,
		"electricite": 1, "edf": 1, "engie": 1, "gaz": 1, "eau": 1, "internet": 1, "box": 1, "forfait": 1,
		"abonnement": 1, "subscription": 1, "ttc": 1, "tva": 1, "vat": 1, "echeance": 1, "prelevement": 1,
		"telephone": 1, "mobile": 1, "electricity": 1, "water": 1, "bill": 2, "receipt": 1, "recu": 1, "ticket de caisse": 2,
	},
	"taxes": {
		"impots": 2, "impot sur le revenu": 2, "avis d'imposition": 2, "avis d imposition": 2, "taxe fonciere": 2,
		"taxe d'habitation": 2, "taxe d habitation": 2, "declaration de revenus": 2, "dgfip": 2, "impots.gouv": 2,
		"tax return": 2, "income tax": 2, "property tax": 2, "steuerbescheid": 2, "finanzamt": 2, "hacienda": 2,
		"belastingdienst": 2, "agenzia delle entrate": 2, "revenu fiscal": 2, "numero fiscal": 1, "quotient familial": 1,
		"prelevement a la source": 1, "irs": 1, "tax": 1, "fiscal": 1,
	},
	"id": {
		"passeport": 2, "passport": 2, "carte nationale d'identite": 2, "carte nationale d identite": 2, "carte d'identite": 2,
		"carte d identite": 2, "identity card": 2, "id card": 2, "permis de conduire": 2, "driving licence": 2,
		"driver's license": 2, "driver license": 2, "titre de sejour": 2, "residence permit": 2, "livret de famille": 2,
		"acte de naissance": 2, "birth certificate": 2, "reisepass": 2, "personalausweis": 2, "pasaporte": 2,
		"passaporto": 2, "paspoort": 2, "nationalite": 1, "nationality": 1, "date de naissance": 1, "date of birth": 1,
		"lieu de naissance": 1, "place of birth": 1, "prefecture": 1, "republique francaise": 1,
	},
	"insurance": {
		"assurance": 2, "insurance": 2, "attestation d'assurance": 2, "contrat d'assurance": 2, "assureur": 2,
		"insurer": 2, "versicherung": 2, "seguro": 2, "assicurazione": 2, "verzekering": 2, "police d'assurance": 2,
		"policy number": 1, "sinistre": 1, "franchise": 1, "garantie": 1, "multirisque": 2, "responsabilite civile": 2,
		"cotisation": 1, "premium": 1, "claim": 1, "maif": 2, "macif": 2, "axa": 2, "allianz": 2, "matmut": 2, "groupama": 2,
	},
	"health": {
		"ordonnance": 2, "prescription": 2, "mutuelle": 2, "securite sociale": 2, "assurance maladie": 2, "ameli": 2,
		"carte vitale": 2, "medecin": 2, "docteur": 1, "doctor": 1, "hopital": 2, "hospital": 2, "pharmacie": 2,
		"pharmacy": 2, "analyses": 1, "laboratoire": 1, "radiologie": 2, "vaccin": 2, "vaccination": 2, "patient": 1,
		"consultation": 1, "remboursement de soins": 2, "dentiste": 2, "dentist": 2, "arzt": 2, "krankenkasse": 2,
		"medico": 1, "ziekenhuis": 2, "health": 1, "sante": 1,
	},
	"bank": {
		"releve de compte": 2, "bank statement": 2, "iban": 2, "bic": 1, "rib": 2, "banque": 2, "bank": 2,
		"credit agricole": 2, "societe generale": 2, "bnp": 2, "caisse d'epargne": 2, "credit mutuel": 2, "la poste": 1,
		"pret": 1, "loan": 1, "emprunt": 2, "mortgage": 2, "solde": 1, "balance": 1, "virement": 1, "transfer": 1,
		"carte bancaire": 2, "kontoauszug": 2, "extracto": 1, "estratto conto": 2, "rekeningafschrift": 2, "livret a": 2,
		"assurance vie": 1, "epargne": 1, "savings": 1,
	},
	"house": {
		"bail": 2, "lease": 2, "loyer": 2, "rent": 2, "quittance de loyer": 2, "proprietaire": 1, "landlord": 2,
		"locataire": 2, "tenant": 2, "etat des lieux": 2, "acte de vente": 2, "notaire": 2, "notary": 2, "copropriete": 2,
		"syndic": 2, "charges locatives": 2, "diagnostic": 1, "devis": 1, "quote": 1, "travaux": 1, "renovation": 1,
		"mietvertrag": 2, "alquiler": 2, "affitto": 2, "huur": 2, "logement": 1, "housing": 1, "maison": 1,
	},
	"car": {
		"carte grise": 2, "certificat d'immatriculation": 2, "certificat d immatriculation": 2, "immatriculation": 2,
		"controle technique": 2, "vehicle registration": 2, "registration certificate": 1, "mot test": 2,
		"vehicule": 2, "vehicle": 2, "voiture": 2, "garage": 1, "vidange": 2, "pneus": 1, "tyres": 1, "tires": 1,
		"kilometrage": 2, "mileage": 2, "fahrzeugschein": 2, "permis": 1, "amende": 1, "fine": 1, "pv": 1, "antai": 2,
	},
	"work": {
		"bulletin de paie": 2, "bulletin de salaire": 2, "fiche de paie": 2, "payslip": 2, "pay slip": 2, "salaire": 2,
		"salary": 2, "contrat de travail": 2, "employment contract": 2, "employeur": 2, "employer": 2, "pole emploi": 2,
		"france travail": 2, "attestation employeur": 2, "net a payer": 2, "brut": 1, "gross pay": 2, "lohnabrechnung": 2,
		"nomina": 2, "busta paga": 2, "loonstrook": 2, "conges payes": 1, "urssaf": 2, "retraite": 1, "pension": 1,
	},
	"school": {
		"ecole": 2, "school": 2, "college": 1, "lycee": 2, "universite": 2, "university": 2, "bulletin scolaire": 2,
		"report card": 2, "inscription": 1, "enrollment": 1, "diplome": 2, "diploma": 2, "certificat de scolarite": 2,
		"cantine": 2, "periscolaire": 2, "creche": 2, "nursery": 1, "baccalaureat": 2, "releve de notes": 2, "transcript": 1,
		"schule": 2, "escuela": 2, "scuola": 2, "eleve": 1, "pupil": 1, "student": 1, "etudiant": 1,
	},
}

// Fold lowers a text and removes its accents, for matching and searching.
func Fold(s string) string {
	t := transform.Chain(norm.NFD, runes.Remove(runes.In(unicode.Mn)), norm.NFC)
	out, _, err := transform.String(t, s)
	if err != nil {
		out = s
	}
	out = strings.ToLower(out)
	// Curly apostrophes are typed and printed as often as straight ones.
	return strings.NewReplacer("’", "'", "‘", "'").Replace(out)
}

// containsWord finds w in s at word boundaries ("rib" is not "tribunal").
func containsWord(s, w string) int {
	n := 0
	for i := 0; ; {
		j := strings.Index(s[i:], w)
		if j < 0 {
			return n
		}
		at := i + j
		end := at + len(w)
		before, _ := utf8.DecodeLastRuneInString(s[:at])
		after, _ := utf8.DecodeRuneInString(s[end:])
		if (at == 0 || !isWordRune(before)) && (end == len(s) || !isWordRune(after)) {
			n++
		}
		i = at + 1
		if n >= 5 {
			return n
		}
	}
}

func isWordRune(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }

// Classify picks the category of a paper from its name and its text: the
// one whose words weigh most (a word counts once, a little more when it is
// repeated), "other" when nothing stands out. extra are the words an
// account added to its categories: each is worth 3, the account's own
// choice beats the built-in hints.
func Classify(name, text string, extra map[string][]string) string {
	s := Fold(name + "\n" + text)
	if len(s) > 64<<10 {
		// The first pages say what a paper is.
		s = s[:64<<10]
	}
	best, bestScore := "other", 0
	for _, c := range Categories {
		score := 0
		for w, weight := range rules[c] {
			if n := containsWord(s, w); n > 0 {
				score += weight
				if n > 1 {
					score++
				}
			}
		}
		for _, w := range extra[c] {
			if w = Fold(strings.TrimSpace(w)); w != "" && containsWord(s, w) > 0 {
				score += 3
			}
		}
		if score > bestScore {
			best, bestScore = c, score
		}
	}
	if bestScore < 2 {
		return "other"
	}
	return best
}
