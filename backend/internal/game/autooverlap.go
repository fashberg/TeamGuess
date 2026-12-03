package game

import (
	"context"
	"hash/fnv"
	"log/slog"
	"math/rand/v2"
	"regexp"
	"strings"
	"unicode"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/realtime"
	"github.com/teamguess/backend/internal/store"
)

// ---- Own questions that duplicate an automatic question type ----
//
// Own (manual) questions should be about what only the creator knows. Asking for data the game already asks
// automatically (birthday from the family tree, department from the directory …) wastes a credit and duplicates the
// automatic question. Detection is rule-based: German/English topic patterns on the normalized question text, mapped
// to the automatic templates of the tenant's edition. A topic only counts when one of its templates is actually in
// use for the tenant (edition catalogue, short-code switch, not disabled for the subject); a real example is then
// generated from the people involved (named people first, then the creator).
//
// Outcome:
//   - hard ("exists"): strong match and an automatic question about these people exists → refused,
//   - soft ("missing_data" | "uncertain"): strong match but the data is missing for these people, or only a weak
//     match → a warning the creator may confirm (CreateInput.ConfirmOverlap),
//   - nil: no overlap (or the matching templates are switched off).

// Overlap reasons.
const (
	OverlapExists      = "exists"       // automatic question exists for these people → refused
	OverlapMissingData = "missing_data" // the template exists, but the data is missing for these people → warning
	OverlapUncertain   = "uncertain"    // weak topic match → warning
)

// Overlap data sources (where the automatic question takes its data from).
const (
	SourceFamilyTree = "family_tree"
	SourceProfile    = "profile"
	SourceOrgChart   = "org_chart"
)

// AutoOverlap: structured reason why an own question duplicates an automatic question type.
type AutoOverlap struct {
	Hard          bool     `json:"hard"`
	Reason        string   `json:"reason"` // exists | missing_data | uncertain
	Topic         string   `json:"topic"`
	Template      string   `json:"template"`
	Source        string   `json:"source"` // family_tree | profile | org_chart
	ExampleDe     string   `json:"exampleDe"`
	ExampleEn     string   `json:"exampleEn"`
	SuggestionsDe []string `json:"suggestionsDe"`
	SuggestionsEn []string `json:"suggestionsEn"`
}

// AutoOverlapError is reported to the client as 422 {"error":"auto_overlap","overlap":{…}}.
type AutoOverlapError struct{ Overlap AutoOverlap }

func (e AutoOverlapError) Error() string { return "auto_overlap" }

// overlapTopic: one kind of data the automatic questions ask about.
type overlapTopic struct {
	key       string
	edition   string
	source    string
	strong    []string // patterns: a match → refusal when an automatic question exists
	weak      []string // patterns: a match → warning at most
	veto      []string // patterns: a match → not this topic (story, experience, preference)
	story     bool     // also apply the common story/experience veto
	needsName bool     // only when a person of the directory is named (relations: "… von Lena")
	templates []string
	exDe      string // fallback example ({name} = the creator)
	exEn      string
	sugDe     []string
	sugEn     []string
	ai        string // English description for the AI moderation prompt

	strongRe, weakRe, vetoRe []*regexp.Regexp
}

// storyVeto: markers of experiences and stories – such questions are welcome even on an automatic topic
// ("Wer hatte als Kind einen Hamster?", "Wer hat schon mal woanders gewohnt?").
var storyVeto = []string{
	`schon (mal|einmal|ein mal)`, `(^| )jemals( |$)`, `noch nie`, `(^| )nie( |$)`, `als kind`, `(^| )früher( |$)`, `(^| )damals( |$)`,
	`kindheit`, `(^| )ever( |$)`, `(^| )once( |$)`, `(^| )never( |$)`, `as a (child|kid)`, `used to`, `childhood`,
	`(^| )(gehabt|hatte|hattest|had)( |$)`, `(^| )(wollte|wanted)( |$)`, `(^| )(traum|dream)`, `lieblings`, `favou?rite`,
}

const (
	animalsDe = `(haustier|hund|hündin|katze|kater|hamster|kaninchen|hase|meerschweinchen|wellensittich|papagei|pferd|pony|schildkröte|fisch|fische|ratte|maus|frettchen|echse|schlange)`
	animalsEn = `(pet|dog|cat|hamster|rabbit|bunny|guinea pig|budgie|parrot|horse|pony|tortoise|turtle|fish|rat|mouse|ferret|lizard|snake)`
	kinDe     = `(onkel|tante|cousin|cousine|neffe|nichte|opa|oma|großvater|großmutter|großonkel|großtante|enkel|enkelin|enkelkind|schwager|schwägerin|schwiegermutter|schwiegervater|schwiegersohn|schwiegertochter|bruder|schwester|urgroßvater|urgroßmutter|uroma|uropa|stiefvater|stiefmutter|stiefsohn|stieftochter|halbbruder|halbschwester)`
	kinEn     = `(uncle|aunt|cousin|nephew|niece|grandpa|grandma|grandfather|grandmother|grandson|granddaughter|grandchild|brother|sister|brother in law|sister in law|mother in law|father in law|son in law|daughter in law|stepfather|stepmother|half brother|half sister)`
	numWords  = `(ein|eine|einen|zwei|drei|vier|fünf|sechs|sieben|acht|neun|zehn|one|two|three|four|five|six|seven|eight|nine|ten|\d+)`
)

var overlapTopics = []*overlapTopic{
	// ---- family edition ----
	{key: "birthday", edition: EditionFamily, source: SourceFamilyTree, story: true,
		strong: []string{`(^| )(geburtstag|birthday|bday)( |$)`, `geburtsdatum`, `date of birth`, `birth ?date`, `geboren am`, `born on`},
		veto: []string{`party`, `feier`, `gefeiert`, `geschenk`, `kuchen`, `torte`, `überrasch`, `celebrat`, `gift`, `present`, `cake`,
			`surprise`, `wunsch`, `wish`, `(^| )an (seinem|ihrem|meinem|deinem|unserem) `, `(^| )zum `, `on (his|her|my|their|your) `, `for (his|her|my|their) `},
		templates: []string{"fam_birthday_month", "fam_birthday_who"},
		exDe:      "In welchem Monat hat {name} Geburtstag?", exEn: "In which month is {name}'s birthday?",
		sugDe: []string{"Wer hat an seinem 18. Geburtstag etwas völlig Verrücktes gemacht?", "Wer hat schon mal einen Geburtstag ganz woanders auf der Welt gefeiert?"},
		sugEn: []string{"Who did something completely crazy on their 18th birthday?", "Who once celebrated their birthday somewhere far away?"},
		ai:    "birthdays (date or month of birth)"},
	{key: "age", edition: EditionFamily, source: SourceFamilyTree, story: true,
		strong: []string{`jahrgang`, `geburtsjahr`, `year of birth`, `birth year`, `(wann|welchem jahr|welchen jahr) .*geboren`, `geboren (im jahr|in den|19\d\d|20\d\d)`,
			`born in (19|20)\d\d`, `born in (which|what) year`, `when was .* born`, `what year was .* born`, `wie alt (ist|wird|wäre|sind|war|bin|bist)`,
			`how old (is|will|would|are|was)`, ` \S+ jahre alt`, `years old`, `altersunterschied`, `age (gap|difference)`, `years apart`,
			`wer (ist|von uns ist) (älter|jünger)`, `who is (older|younger)`, `(älter|jünger) als`, `(older|younger) than`},
		weak:      []string{`(^| )(älteste|ältester|ältesten|jüngste|jüngster|jüngsten|oldest|youngest)( |$)`},
		veto:      []string{`als (er|sie|ich|du)`, `(^| )when (he|she|i|you)`, `mit \d+ jahren`, `at the age`, `im alter von`, `at age`},
		templates: []string{"fam_age", "fam_birth_year", "fam_older", "fam_age_gap"},
		exDe:      "Wie alt ist {name}?", exEn: "How old is {name}?",
		sugDe: []string{"Wer hat mit 16 schon allein eine große Reise gemacht?", "Wer hat in seinem Leben schon in drei verschiedenen Jahrzehnten denselben Verein angefeuert?"},
		sugEn: []string{"Who went on a big trip alone at 16?", "Who has been cheering for the same club for three decades?"},
		ai:    "age, birth year, who is older/younger, age gaps"},
	{key: "wedding", edition: EditionFamily, source: SourceFamilyTree, story: true,
		strong: []string{`(wann|welchem jahr|welchen jahr) .*(geheiratet|hochzeit)`, `hochzeitsjahr`, `hochzeitstag`, `hochzeitsdatum`, `wie lange .*verheiratet`,
			`seit wann .*verheiratet`, `seit \S+ jahren verheiratet`, `verheiratet seit`, `wie ?viele (ehe)?jahre .*verheiratet`,
			`wie ?viele ehejahre`, `wie ?vielen jahren .*verheiratet`, `how many years .*married`, `when did .*(get married|marry|wed)`, `what year did .*marr`,
			`wedding (year|anniversary|date)`, `how long .*married`, `married for`, `years of marriage`, `am längsten verheiratet`, `married the longest`},
		templates: []string{"fam_wedding_year_civil", "fam_wedding_year_church", "fam_wedding_years_both", "fam_married_years", "fam_married_years_church"},
		exDe:      "In welchem Jahr hat {name} standesamtlich geheiratet?", exEn: "In which year did {name} have the civil wedding?",
		sugDe: []string{"Wer hatte auf der eigenen Hochzeit eine echte Panne?", "Wer hat seinen Heiratsantrag an einem ganz ungewöhnlichen Ort gemacht?"},
		sugEn: []string{"Who had a real mishap at their own wedding?", "Who proposed in a really unusual place?"},
		ai:    "wedding years and how long someone has been married"},
	{key: "ex_partner", edition: EditionFamily, source: SourceFamilyTree, story: true,
		strong:    []string{`(^| )ex ?(mann|frau|partner|partnerin|freund|freundin|ehemann|ehefrau|husband|wife)`, `geschieden`, `divorced`, `former (wife|husband|spouse|partner)`},
		templates: []string{"fam_ex_partner_of"},
		exDe:      "Mit wem war {name} früher verheiratet?", exEn: "Who was {name} married to before?",
		sugDe: []string{"Wer hat schon einmal ganz allein ein Haus renoviert?", "Wer hat einen Neuanfang in einer völlig anderen Stadt gewagt?"},
		sugEn: []string{"Who once renovated a whole house alone?", "Who dared a fresh start in a completely different city?"},
		ai:    "former spouses and divorces"},
	{key: "partner", edition: EditionFamily, source: SourceFamilyTree, story: true, needsName: true,
		strong: []string{`mit wem ist .*(verheiratet|zusammen)`, `wer ist (mit \S+( \S+)? )?verheiratet`, `(^| )(ehemann|ehefrau|ehepartner|ehepartnerin|partner|partnerin|mann|frau) von`,
			`who is .*married to`, `who is .*(husband|wife|partner)( |$)`, `whose (husband|wife|partner)`, `wessen (ehemann|ehefrau|partner|partnerin|mann|frau)`},
		veto:      []string{`seit`, `wie lange`, `how long`, `(^| )since( |$)`, `(^| )ex`},
		templates: []string{"fam_partner_of"},
		exDe:      "Mit wem ist {name} verheiratet?", exEn: "Who is {name} married to?",
		sugDe: []string{"Wer hat sich auf einem Konzert verliebt?", "Wer hat beim ersten Date etwas richtig Peinliches erlebt?"},
		sugEn: []string{"Who fell in love at a concert?", "Who had a really embarrassing first date?"},
		ai:    "who is married to / the partner of whom"},
	{key: "parents", edition: EditionFamily, source: SourceFamilyTree, story: true, needsName: true,
		strong: []string{`wer ist (die mutter|der vater|die mama|der papa|die mutti|der vati|die tochter|der sohn|ein kind|das kind) von`,
			`wessen (mutter|vater|mama|papa|sohn|tochter|kind)( |$)`, `who is .*(mother|father|mom|mum|dad|son|daughter|child)( |$)`,
			`whose (mother|father|mom|mum|dad|son|daughter|child)( |$)`},
		veto:      []string{`schwieger`, `in law`, `(^| )(pate|patin|god)`, `stief`, `step`},
		templates: []string{"fam_mother_of", "fam_father_of", "fam_child_of"},
		exDe:      "Wer ist die Mutter von {name}?", exEn: "Who is {name}'s mother?",
		sugDe: []string{"Wessen Mutter hat ein legendäres Familienrezept erfunden?", "Wer hat mit seinem Vater schon mal eine Nacht im Zelt verbracht?"},
		sugEn: []string{"Whose mother invented a legendary family recipe?", "Who once spent a night in a tent with their father?"},
		ai:    "parents and children (who is the mother/father/child of whom)"},
	{key: "count_children", edition: EditionFamily, source: SourceFamilyTree, story: true,
		strong: []string{`wie viele kinder`, `how many (children|kids)`, `wer hat ` + numWords + ` kinder`, `who has ` + numWords + ` (children|kids)`,
			`anzahl (der )?kinder`, `number of (children|kids)`},
		veto:      []string{`enkel`, `grand`},
		templates: []string{"fam_count_children"},
		exDe:      "Wie viele Kinder hat {name}?", exEn: "How many children does {name} have?",
		sugDe: []string{"Wer hat seinen Kindern schon mal eine selbst erfundene Gute-Nacht-Geschichte erzählt?", "Wer hat mit den Kindern ein ganz verrücktes Familienritual?"},
		sugEn: []string{"Who has told their kids a self-invented bedtime story?", "Who has a really quirky family ritual with the kids?"},
		ai:    "number of children"},
	{key: "count_grandchildren", edition: EditionFamily, source: SourceFamilyTree, story: true,
		strong:    []string{`wie viele enkel`, `how many grand(children|kids|sons|daughters)`, `wer hat ` + numWords + ` enkel`, `who has ` + numWords + ` grand(children|kids)`},
		templates: []string{"fam_count_grandchildren"},
		exDe:      "Wie viele Enkelkinder hat {name}?", exEn: "How many grandchildren does {name} have?",
		sugDe: []string{"Wer hat mit den Enkeln schon mal ein Baumhaus gebaut?", "Wer bringt den Enkeln gerade ein besonderes Hobby bei?"},
		sugEn: []string{"Who once built a treehouse with the grandchildren?", "Who is teaching the grandchildren a special hobby?"},
		ai:    "number of grandchildren"},
	{key: "count_siblings", edition: EditionFamily, source: SourceFamilyTree, story: true,
		strong: []string{`wie viele (geschwister|brüder|schwestern)`, `how many (siblings|brothers|sisters)`, `wer hat ` + numWords + ` (geschwister|brüder|schwestern)`,
			`who has ` + numWords + ` (siblings|brothers|sisters)`, `einzelkind`, `only child`},
		weak:      []string{`wer hat (einen|eine) (bruder|schwester)( |$)`, `who has an? (brother|sister)( |$)`},
		templates: []string{"fam_count_siblings"},
		exDe:      "Wie viele Geschwister hat {name} (inkl. Halbgeschwister)?", exEn: "How many siblings (incl. half-siblings) does {name} have?",
		sugDe: []string{"Wer hat mit seinen Geschwistern mal eine Bande gegründet?", "Wer hat seinem Bruder oder seiner Schwester den legendärsten Streich gespielt?"},
		sugEn: []string{"Who founded a secret gang with their siblings?", "Who played the most legendary prank on a brother or sister?"},
		ai:    "number of siblings"},
	{key: "count_cousins", edition: EditionFamily, source: SourceFamilyTree, story: true,
		strong:    []string{`wie viele (cousins|cousinen|vettern|basen)`, `how many cousins`},
		templates: []string{"fam_count_cousins"},
		exDe:      "Wie viele Cousins und Cousinen hat {name}?", exEn: "How many first cousins does {name} have?",
		sugDe: []string{"Wer hat mit seinen Cousins die wildesten Sommerferien verbracht?", "Wer hat bei einem Familienfest mal alle zum Lachen gebracht?"},
		sugEn: []string{"Who spent the wildest summer holidays with their cousins?", "Who once made everybody laugh at a family party?"},
		ai:    "number of cousins"},
	{key: "kinship", edition: EditionFamily, source: SourceFamilyTree, story: true, needsName: true,
		strong: []string{`wie (ist|sind) .*verwandt`, `wie verwandt`, `how (is|are) .*related`, `verwandtschaftsgrad`, `wer ist (der|die|das|ein|eine) ` + kinDe + ` von`,
			`wessen ` + kinDe + `( |$)`, `who is .*` + kinEn + `( |$)`, `whose ` + kinEn + `( |$)`},
		veto:      []string{`(^| )(pate|patin|god)`},
		templates: []string{"fam_kinship_label", "fam_kinship_person"},
		exDe:      "Wie ist {name} mit dir verwandt?", exEn: "How is {name} related to you?",
		sugDe: []string{"Mit wem aus der Familie hast du schon mal ein richtiges Abenteuer erlebt?", "Wer hat von Oma oder Opa ein besonderes Talent geerbt?"},
		sugEn: []string{"Who had a real adventure with a relative?", "Who inherited a special talent from grandma or grandpa?"},
		ai:    "how two people are related (uncle, cousin, grandparent …)"},
	{key: "godparents", edition: EditionFamily, source: SourceFamilyTree, story: true,
		strong:    []string{`(^| )(pate|patin|paten|patenkind|patenkinder|patenonkel|patentante|taufpate|taufpatin|godparent|godparents|godmother|godfather|godchild|godson|goddaughter)( |$)`},
		veto:      []string{`firm`},
		templates: []string{"fam_godparent_of", "fam_godchild_of"},
		exDe:      "Wer ist Pate oder Patin von {name}?", exEn: "Who is {name}'s godparent?",
		sugDe: []string{"Wer hat mit seinem Patenkind schon einen ganz besonderen Ausflug gemacht?", "Wer hat zur Taufe ein ungewöhnliches Geschenk bekommen?"},
		sugEn: []string{"Who took their godchild on a very special trip?", "Who got an unusual christening present?"},
		ai:    "godparents and godchildren"},
	{key: "maiden_name", edition: EditionFamily, source: SourceFamilyTree, story: true,
		strong:    []string{`mädchenname`, `geburtsname`, `(^| )geborene( |$)`, `maiden name`, `(^| )née( |$)`, `birth name`},
		templates: []string{"fam_maiden_name", "fam_maiden_who"},
		exDe:      "Wie lautet der Geburtsname von {name}?", exEn: "What is {name}'s maiden name?",
		sugDe: []string{"Wer weiß, woher der eigene Familienname ursprünglich stammt?", "Wer hat zur Hochzeit eine ungewöhnliche Namensentscheidung getroffen?"},
		sugEn: []string{"Who knows where their family name originally comes from?", "Who made an unusual name decision when marrying?"},
		ai:    "maiden names / birth names"},
	{key: "middle_name", edition: EditionFamily, source: SourceFamilyTree, story: true,
		strong:    []string{`zweitname`, `zweite[rn]? vorname`, `mittelname`, `weitere[rn]? vorname`, `middle name`, `second (given|first) name`},
		templates: []string{"fam_middle_name"},
		exDe:      "Wie lautet der zweite Vorname von {name}?", exEn: "What is {name}'s middle name?",
		sugDe: []string{"Wer ist nach einem ganz besonderen Menschen benannt?", "Wer hätte beinahe einen völlig anderen Vornamen bekommen?"},
		sugEn: []string{"Who is named after a very special person?", "Who almost got a completely different first name?"},
		ai:    "middle names"},
	{key: "nickname", edition: EditionFamily, source: SourceFamilyTree, story: true,
		strong: []string{`spitzname`, `kosename`, `rufname`, `nickname`, `nick name`},
		weak:   []string{`(^| )genannt( |$)`, `goes by`},
		veto: []string{`schule`, `school`, `studium`, `(^| )uni( |$)`, `university`, `bundeswehr`, `army`, `verein`, `(^| )club( |$)`, `mannschaft`,
			`team`, `arbeit`, `work`, `freunde`, `friends`},
		templates: []string{"fam_nickname_of", "fam_nickname_who", "fam_real_name"},
		exDe:      "Wie wird {name} in der Familie genannt?", exEn: "What is {name}'s nickname?",
		sugDe: []string{"Wer hatte in der Schule einen besonders lustigen Spitznamen – und warum?", "Wer hat seinen Spitznamen einem peinlichen Missgeschick zu verdanken?"},
		sugEn: []string{"Who had a particularly funny nickname at school – and why?", "Who owes their nickname to an embarrassing mishap?"},
		ai:    "nicknames as recorded in the family tree"},
	{key: "residence", edition: EditionFamily, source: SourceFamilyTree, story: true,
		strong: []string{`wo (wohnt|lebt)`, `wer (wohnt|lebt) (in|im|am|auf|bei) `, `in welche[rmn]? (stadt|ort|land|bundesland|dorf|gegend) (wohnt|lebt)`, `wohnort`,
			`where does .*live`, `who lives (in|on|at|near) `, `which (city|town|country|village) does .*live`, `place of residence`, `lives in `},
		veto: []string{`gewohnt`, `gelebt`, `(^| )lived( |$)`, `ausland`, `abroad`, `urlaub`, `vacation`, `holiday`, `umgezogen`, `(^| )moved( |$)`,
			`(wohnt|lebt) (in|im|auf) (einem|einer|ein|einen) `, `lives (in|on) (a|an) `, `nachbar`, `neighbo`, `wg`, `flat share`},
		templates: []string{"fam_residence"},
		exDe:      "Wo wohnt {name}?", exEn: "Where does {name} live?",
		sugDe: []string{"Wer hat schon mal an einem ganz ungewöhnlichen Ort übernachtet?", "Wer kennt in seiner Stadt einen Geheimtipp, den sonst keiner kennt?"},
		sugEn: []string{"Who has slept in a really unusual place?", "Who knows a secret spot in their town nobody else knows?"},
		ai:    "where someone lives (place of residence)"},
	{key: "profession", edition: EditionFamily, source: SourceFamilyTree, story: true,
		strong: []string{`von beruf`, `welchen beruf`, `(^| )beruflich( |$)`, `als was arbeitet`, `was arbeitet`, `wer arbeitet als`, `do for a living`,
			`what is .*(job|profession|occupation)( |$)`, `who works as`, `(profession|occupation) of`},
		veto: []string{`traumberuf`, `erste[rn]? (job|beruf)`, `first job`, `nebenjob`, `ferienjob`, `studentenjob`, `side job`, `summer job`,
			`werden`, `(^| )become( |$)`, `ausbildung`, `gelernt`, `studiert`, `studied`},
		templates: []string{"fam_profession"},
		exDe:      "Was ist {name} von Beruf?", exEn: "What is {name}'s profession?",
		sugDe: []string{"Wer hat den ungewöhnlichsten Ferienjob gehabt?", "Wer wollte als Kind einen ganz anderen Beruf ergreifen?"},
		sugEn: []string{"Who had the most unusual summer job?", "Who wanted a completely different job as a child?"},
		ai:    "someone's profession"},
	{key: "pets", edition: EditionFamily, source: SourceFamilyTree, story: true,
		strong: []string{`(wie heißt|wie heisst|name) .*` + animalsDe, animalsDe + ` .*(heißt|heisst|namens)`, `wem gehört (der|die|das) ` + animalsDe,
			`wessen ` + animalsDe, `wer hat (einen|eine|ein|zwei|drei) ` + animalsDe, `was für ein (haustier|tier)`, `welche[rns]? (haustier|tierart)`,
			`whose ` + animalsEn, `who owns (a|an|the) ` + animalsEn, `what is .*` + animalsEn + `'?s? name`, animalsEn + ` (called|named)`,
			`who has (a|an|two|three) ` + animalsEn, `what (kind|type|species) of (pet|animal)`},
		veto: []string{`angst`, `allergi`, `afraid`, `allergic`, `gebissen`, `bitten`, `zoo`, `safari`, `wild`, `gerettet`, `rescued`, `gefunden`, `(^| )found( |$)`,
			`(^| )(stoff|kuscheltier|plüsch)`, `stuffed`, `toy`, `gegessen`, `(^| )ate( |$)`, `geritten`, `(^| )rode( |$)`},
		templates: []string{"fam_pet_name", "fam_pet_owner", "fam_pet_species", "fam_pet_age", "fam_pet_photo_owner", "fam_pet_photo_name"},
		exDe:      "Wie heißt das Haustier von {name}?", exEn: "What is the name of {name}'s pet?",
		sugDe: []string{"Wessen Haustier hat schon mal etwas richtig Verrücktes angestellt?", "Wer hatte als Kind ein ganz ungewöhnliches Haustier?"},
		sugEn: []string{"Whose pet once got up to something really crazy?", "Who had a really unusual pet as a child?"},
		ai:    "pets recorded in the family tree (name, owner, species, age)"},
	{key: "generation", edition: EditionFamily, source: SourceFamilyTree, story: true,
		strong:    []string{`welche[rnm]? generation`, `which generation`, `same generation`, `(gleichen|selben) generation`},
		templates: []string{"fam_generation", "fam_same_generation"},
		exDe:      "Zu welcher Generation gehört {name}?", exEn: "Which generation does {name} belong to?",
		sugDe: []string{"Wer hat sich von der älteren Generation ein besonderes Handwerk zeigen lassen?", "Wer hat ein Erbstück, zu dem es eine echte Geschichte gibt?"},
		sugEn: []string{"Who learned a special craft from the older generation?", "Who owns an heirloom with a real story behind it?"},
		ai:    "which generation someone belongs to"},
	{key: "deceased", edition: EditionFamily, source: SourceFamilyTree, story: false,
		strong: []string{`(wann|welchem jahr|welchen jahr) .*(gestorben|verstorben)`, `todesjahr`, `sterbejahr`, `todestag`, `when did .*(die|pass away)`,
			`(died|passed away) in (19|20)\d\d`, `(gestorben|verstorben) (19|20)\d\d`, `(19|20)\d\d (gestorben|verstorben)`, `year .*(died|passed away)`},
		templates: []string{"fam_deceased_year"},
		exDe:      "In welchem Jahr ist {name} gestorben?", exEn: "In which year did {name} die?",
		sugDe: []string{"Wer hat von einem verstorbenen Verwandten ein Lieblingsrezept übernommen?", "Wer erzählt heute noch die beste Anekdote über Uroma oder Uropa?"},
		sugEn: []string{"Who took over a favourite recipe from a late relative?", "Who still tells the best anecdote about great-grandma or great-grandpa?"},
		ai:    "year of death"},
	{key: "friends", edition: EditionFamily, source: SourceFamilyTree, story: true, needsName: true,
		strong:    []string{`wer ist (mit \S+( \S+)? )?befreundet`, `befreundet mit`, `(^| )(beste[rn]? )?(freund|freundin) von`, `who is friends with`, `(^| )friend of`, `friends with`},
		templates: []string{"fam_friend_of"},
		exDe:      "Wer ist mit {name} befreundet?", exEn: "Who is friends with {name}?",
		sugDe: []string{"Wer hat mit seiner besten Freundin oder seinem besten Freund schon ein echtes Abenteuer erlebt?", "Wer hat eine Freundschaft, die schon seit dem Kindergarten hält?"},
		sugEn: []string{"Who had a real adventure with their best friend?", "Who has a friendship that has lasted since kindergarten?"},
		ai:    "friendships recorded in the family tree"},
	{key: "neighbors", edition: EditionFamily, source: SourceFamilyTree, story: true, needsName: true,
		strong:    []string{`(^| )(nachbar|nachbarin|nachbarn)( |$)`, `neighbou?rs?( |$)`},
		templates: []string{"fam_neighbor_of"},
		exDe:      "Wer ist Nachbar:in von {name}?", exEn: "Who is {name}'s neighbour?",
		sugDe: []string{"Wer hat mit den Nachbarn schon mal ein legendäres Straßenfest gefeiert?", "Wer hat schon mal einem Nachbarn aus einer echten Klemme geholfen?"},
		sugEn: []string{"Who celebrated a legendary street party with the neighbours?", "Who helped a neighbour out of a real jam?"},
		ai:    "neighbours recorded in the family tree"},
	{key: "colleagues", edition: EditionFamily, source: SourceFamilyTree, story: true, needsName: true,
		strong:    []string{`(kollege|kollegin|kolleg in|kollegen) von`, `arbeitet mit .*zusammen`, `colleague of`, `works with`, `(chef|chefin|vorgesetzte[rn]?|boss) von`, `arbeitet (für|bei) `, `(boss|manager) of`, `works for`},
		templates: []string{"fam_colleague_of", "fam_boss_of", "fam_employee_of"},
		exDe:      "Wer ist Kolleg:in von {name}?", exEn: "Who is {name}'s colleague?",
		sugDe: []string{"Wer hat im Job schon mal etwas richtig Kurioses erlebt?", "Wer hat bei der Arbeit eine ganz besondere Auszeichnung bekommen?"},
		sugEn: []string{"Who experienced something really odd at work?", "Who got a very special award at work?"},
		ai:    "colleagues and bosses recorded in the family tree"},
	{key: "household", edition: EditionFamily, source: SourceFamilyTree, story: true,
		strong:    []string{`zu welcher familie gehört`, `welche[rmn]? (familie|haushalt) gehört`, `which (family|household) does .*belong`, `haushalt`, `household`},
		templates: []string{"fam_household"},
		exDe:      "Zu welcher Familie gehört {name}?", exEn: "Which family does {name} belong to?",
		sugDe: []string{"Welche Familientradition gibt es nur bei dir zu Hause?", "Wer hat zu Hause ein ganz verrücktes Ritual?"},
		sugEn: []string{"Which family tradition exists only in your home?", "Who has a really quirky ritual at home?"},
		ai:    "which household someone belongs to"},
	{key: "photo", edition: EditionFamily, source: SourceFamilyTree,
		weak:      []string{`^ (wer ist das|wer ist auf (dem|diesem) (foto|bild)|who is this|who is (in|on) (the|this) (photo|picture)) $`},
		templates: []string{"fam_photo_who", "fam_name_photo"},
		exDe:      "Wer ist das? (mit dem Foto von {name})", exEn: "Who is this? (with {name}'s photo)",
		sugDe: []string{"Wer ist das auf diesem Kinderfoto?", "Wer ist auf diesem Urlaubsfoto von vor 20 Jahren zu sehen?"},
		sugEn: []string{"Who is this on the childhood photo?", "Who is in this holiday photo from 20 years ago?"},
		ai:    "recognizing someone from their current profile photo"},

	// ---- company edition ----
	{key: "department", edition: EditionCompany, source: SourceOrgChart, story: true,
		strong: []string{`in welche[rmn]? (abteilung|bereich|team) (arbeitet|arbeiten|sitzt)`, `welche[rmn]? abteilung (gehört|arbeitet)`,
			`wer arbeitet in (der|unserer|dem) (abteilung|team|bereich)`, `wer gehört zu(r)? (der |dem )?(abteilung|team)`,
			`which (department|team) (does|do) .*work`, `who works in (the|our) .*(department|team)`, `who is in (the|our) .*department`,
			`which department (is|does) .*(belong|in)`},
		templates: []string{"name_department", "photo_department", "dept_member"},
		exDe:      "In welcher Abteilung arbeitet {name}?", exEn: "Which department does {name} work in?",
		sugDe: []string{"Wer hat in seiner Abteilung ein ganz besonderes Ritual eingeführt?", "Wer hat schon mal in einer ganz anderen Abteilung ausgeholfen – und was gelernt?"},
		sugEn: []string{"Who introduced a special ritual in their department?", "Who once helped out in a completely different department – and learned what?"},
		ai:    "which department someone works in"},
	{key: "job_title", edition: EditionCompany, source: SourceProfile, story: true,
		strong: []string{`welche (position|stelle|funktion|rolle|jobbezeichnung|berufsbezeichnung) hat`, `jobtitel`, `stellenbezeichnung`, `berufsbezeichnung`,
			`job title`, `what is .*(position|role|job title)( |$)`, `which (position|role) does`, `wer arbeitet als`, `who works as`, `von beruf`,
			`welchen job hat`, `do for a living`},
		veto: []string{`traumberuf`, `erste[rn]? (job|beruf)`, `first job`, `nebenjob`, `ferienjob`, `studentenjob`, `side job`, `summer job`,
			`werden`, `(^| )become( |$)`, `ausbildung`, `gelernt`, `studiert`, `studied`},
		templates: []string{"name_title"},
		exDe:      "Welche Position hat {name}?", exEn: "What is {name}'s job title?",
		sugDe: []string{"Wer hatte vor diesem Job den ungewöhnlichsten Beruf?", "Wer hat den kuriosesten Ferienjob gehabt?"},
		sugEn: []string{"Who had the most unusual job before this one?", "Who had the oddest summer job?"},
		ai:    "job titles / positions"},
	{key: "manager", edition: EditionCompany, source: SourceOrgChart, story: true, needsName: true,
		strong: []string{`führungskraft`, `vorgesetzte`, `(chef|chefin|boss|teamleiter|teamleiterin|teamlead) von`, `berichtet (direkt )?an`, `wer leitet`,
			`reports? (directly )?to`, `(manager|boss|supervisor|team lead) of`, `who is .*(manager|boss|supervisor)( |$)`, `whose (manager|boss)`,
			`wessen (chef|chefin|führungskraft)`},
		templates: []string{"manager_of", "reports_to"},
		exDe:      "Wer ist die Führungskraft von {name}?", exEn: "Who is {name}'s manager?",
		sugDe: []string{"Wer hat mit seinem Team schon mal ein verrücktes Offsite erlebt?", "Wer hat seine beste Idee in einem ganz unerwarteten Moment gehabt?"},
		sugEn: []string{"Who went on a crazy offsite with their team?", "Who had their best idea at a totally unexpected moment?"},
		ai:    "who manages whom / reporting lines"},
	{key: "tenure", edition: EditionCompany, source: SourceProfile, story: true,
		strong: []string{`seit wann .*(bei uns|in der firma|im unternehmen|im team|dabei|hier)`, `wie lange .*(bei uns|in der firma|im unternehmen|schon dabei|hier)`,
			`wie viele jahre .*(bei uns|in der firma|im unternehmen|dabei)`, `eintrittsdatum`, `eintrittsjahr`, `firmenzugehörigkeit`, `betriebszugehörigkeit`,
			`dienstjubiläum`, `am (längsten|kürzesten) (bei uns|dabei|in der firma|im unternehmen)`, `how long has .*been (with us|at the company|here|on the team)`,
			`how many years .*(with us|at the company|here)`, `start date`, `hire date`, `joined the company`, `work anniversary`, `longest (with us|at the company|here)`},
		templates: []string{"years_at_company"},
		exDe:      "Seit wie vielen Jahren ist {name} schon bei uns?", exEn: "How many years has {name} been with us?",
		sugDe: []string{"Wer hatte den chaotischsten ersten Arbeitstag?", "Wer hat bei uns schon das kurioseste Projekt erlebt?"},
		sugEn: []string{"Who had the most chaotic first day at work?", "Who has worked on the oddest project here?"},
		ai:    "how long someone has been with the company (hire date)"},
	{key: "short_code", edition: EditionCompany, source: SourceProfile, story: false,
		strong:    []string{`kürzel`, `kurzzeichen`, `namenskürzel`, `short ?code`, `(^| )initials( |$)`, `(^| )initialen( |$)`, `(^| )upn( |$)`},
		templates: []string{"photo_code", "dept_code", "code_photo"},
		exDe:      "Welches Kürzel hat {name}?", exEn: "What is {name}'s short code?",
		sugDe: []string{"Wer hat die ungewöhnlichste Sammlung zu Hause?", "Wer spricht eine Sprache, die hier niemand vermuten würde?"},
		sugEn: []string{"Who has the most unusual collection at home?", "Who speaks a language nobody here would guess?"},
		ai:    "short codes / initials"},
	{key: "name_spelling", edition: EditionCompany, source: SourceProfile, story: false, needsName: true,
		strong:    []string{`wie schreibt (man|sich)`, `schreibweise`, `richtig geschrieben`, `how do you spell`, `how is .*spelled`, `spelling of`},
		templates: []string{"name_spelling", "surname_spelling"},
		exDe:      "Wie schreibt sich {name} richtig?", exEn: "How is {name} spelled?",
		sugDe: []string{"Wer hat eine lustige Geschichte zu seinem eigenen Namen?", "Wessen Name wird am häufigsten falsch ausgesprochen – und wie richtig?"},
		sugEn: []string{"Who has a funny story about their own name?", "Whose name gets mispronounced the most – and how is it said?"},
		ai:    "spelling of colleagues' names"},
	{key: "photo", edition: EditionCompany, source: SourceProfile,
		weak:      []string{`^ (wer ist das|wer ist auf (dem|diesem) (foto|bild)|who is this|who is (in|on) (the|this) (photo|picture)) $`},
		templates: []string{"photo_who", "name_photo"},
		exDe:      "Wer ist das? (mit dem Profilfoto von {name})", exEn: "Who is this? (with {name}'s profile photo)",
		sugDe: []string{"Wer ist das auf diesem Kinderfoto?", "Wer ist auf diesem Urlaubsfoto von vor 20 Jahren zu sehen?"},
		sugEn: []string{"Who is this on the childhood photo?", "Who is in this holiday photo from 20 years ago?"},
		ai:    "recognizing someone from their current profile photo"},
}

var storyVetoRe []*regexp.Regexp

func compileAll(ps []string) []*regexp.Regexp {
	out := make([]*regexp.Regexp, len(ps))
	for i, p := range ps {
		out[i] = regexp.MustCompile(p)
	}
	return out
}

func init() {
	storyVetoRe = compileAll(storyVeto)
	for _, t := range overlapTopics {
		t.strongRe, t.weakRe, t.vetoRe = compileAll(t.strong), compileAll(t.weak), compileAll(t.veto)
	}
}

// normalizeOverlap: lower case, every non-letter/digit (except the apostrophe) → space, one space between words
// and one on each side (" wer hat am 13 09 geburtstag ").
func normalizeOverlap(s string) string {
	s = strings.ToLower(strings.NewReplacer("’", "'", "`", "'").Replace(s))
	var b strings.Builder
	b.WriteByte(' ')
	space := true
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '\'' {
			b.WriteRune(r)
			space = false
		} else if !space {
			b.WriteByte(' ')
			space = true
		}
	}
	if !space {
		b.WriteByte(' ')
	}
	return b.String()
}

func anyMatch(res []*regexp.Regexp, s string) bool {
	for _, re := range res {
		if re.MatchString(s) {
			return true
		}
	}
	return false
}

// match strength of a normalized text: 0 none, 1 weak, 2 strong.
func (t *overlapTopic) match(norm string) int {
	if anyMatch(t.vetoRe, norm) || (t.story && anyMatch(storyVetoRe, norm)) {
		return 0
	}
	if anyMatch(t.strongRe, norm) {
		return 2
	}
	if anyMatch(t.weakRe, norm) {
		return 1
	}
	return 0
}

// MentionsAutoTopic: the text matches a topic of the automatic questions of the edition (patterns only).
func MentionsAutoTopic(text, edition string) bool {
	norm := normalizeOverlap(text)
	for _, t := range overlapTopics {
		if t.edition == edition && t.match(norm) > 0 {
			return true
		}
	}
	return false
}

// templateInUse: the template is part of the tenant's automatic questions (edition catalogue + short-code switch).
func templateInUse(key, edition string, shortcodes bool) *Template {
	for i, t := range TemplatesFor(edition) {
		if t.Key == key {
			if t.Shortcodes && !shortcodes {
				return nil
			}
			return &TemplatesFor(edition)[i]
		}
	}
	return nil
}

// AutoTopicsFor: English descriptions of the topics the tenant's automatic questions cover (AI moderation hint).
func AutoTopicsFor(edition string, shortcodes bool) []string {
	var out []string
	seen := map[string]bool{}
	for _, t := range overlapTopics {
		if t.edition != edition || seen[t.ai] {
			continue
		}
		for _, k := range t.templates {
			if templateInUse(k, edition, shortcodes) != nil {
				seen[t.ai] = true
				out = append(out, t.ai)
				break
			}
		}
	}
	return out
}

// OverlapInput: the own question to check.
type OverlapInput struct {
	Text       string
	Category   string // personal | general
	Shortcodes bool   // tenant switch for the short-code templates
	// Disabled: "template|subject" switched off (autogen_stats); nil = none
	Disabled map[string]bool
	// Extra: further people involved besides those named in the text (staff check: subject, correct answer)
	Extra []uuid.UUID
}

// DetectAutoOverlap checks an own question of creator against the automatic question types of the directory's
// edition (see the file comment). nil = no overlap.
func DetectAutoOverlap(d *Directory, creator uuid.UUID, in OverlapInput) *AutoOverlap {
	if d == nil {
		return nil
	}
	norm := normalizeOverlap(in.Text)
	edition := d.Edition()
	self := d.Get(creator)
	selfID := uuid.Nil
	if self != nil {
		selfID = self.ID
	}
	var named []*store.DirEntry
	seen := map[uuid.UUID]bool{}
	for _, id := range append(namedIn(d, store.Question{TextDe: &in.Text}), in.Extra...) {
		if e := d.byID[id]; e != nil && id != selfID && !seen[id] {
			seen[id] = true
			named = append(named, e)
		}
	}
	subjects := append([]*store.DirEntry{}, named...)
	if self != nil {
		subjects = append(subjects, self)
	}
	h := fnv.New64a()
	_, _ = h.Write([]byte(norm))
	rng := rand.New(rand.NewPCG(h.Sum64(), 7))

	var soft *AutoOverlap
	for _, t := range overlapTopics {
		if t.edition != edition {
			continue
		}
		strength := t.match(norm)
		if strength == 0 || (t.needsName && len(named) == 0) {
			continue
		}
		var temps []*Template
		for _, k := range t.templates {
			if tp := templateInUse(k, edition, in.Shortcodes); tp != nil {
				temps = append(temps, tp)
			}
		}
		if len(temps) == 0 {
			continue // switched off for this tenant (e.g. household, short codes)
		}
		if in.Category == "general" && len(named) == 0 {
			strength = min(strength, 1) // general question about nobody in particular: only a warning
		}
		g, eligible, onlyDisabled := overlapExample(d, temps, subjects, in.Disabled, rng)
		if onlyDisabled {
			continue // the matching automatic questions are switched off for these people
		}
		ov := AutoOverlap{Topic: t.key, Source: t.source, SuggestionsDe: t.sugDe, SuggestionsEn: t.sugEn, Template: temps[0].Key}
		if g != nil {
			ov.Template, ov.ExampleDe, ov.ExampleEn = g.Template, g.TextDe, g.TextEn
			if strings.HasSuffix(g.Template, "photo_who") { // "Wer ist das?" alone doesn't show the photo
				ov.ExampleDe, ov.ExampleEn = fillName(t.exDe, subjectName(subjects)), fillName(t.exEn, subjectName(subjects))
			}
		} else {
			ov.ExampleDe, ov.ExampleEn = fillName(t.exDe, subjectName(subjects)), fillName(t.exEn, subjectName(subjects))
		}
		switch {
		case strength == 2 && g != nil:
			ov.Hard, ov.Reason = true, OverlapExists
			return &ov
		case strength == 2 && !eligible:
			ov.Reason = OverlapMissingData
		default:
			ov.Reason = OverlapUncertain
		}
		if soft == nil {
			soft = &ov
		}
	}
	return soft
}

func subjectName(subjects []*store.DirEntry) string {
	if len(subjects) == 0 {
		return "…"
	}
	return subjects[0].Name
}

func fillName(s, name string) string { return strings.ReplaceAll(s, "{name}", name) }

// overlapExample generates a real automatic question of one of temps about one of subjects (pets of a subject for
// pet templates). eligible: some template applies to some subject at all; onlyDisabled: all applicable pairs are
// switched off.
func overlapExample(d *Directory, temps []*Template, subjects []*store.DirEntry, disabled map[string]bool, rng *rand.Rand) (g *Generated, eligible, onlyDisabled bool) {
	enabled := false
	o := GenOpts{Level: 99, Shortcodes: true, Edition: d.Edition()}
	for _, t := range temps {
		for _, s := range subjects {
			cands := []*store.DirEntry{s}
			if t.Pool != nil && d.fam != nil { // pet templates: the subject is the pet
				cands = d.entries(d.fam.g.Pets(s.ID))
			}
			for _, c := range cands {
				if d.byID[c.ID] == nil || !t.Eligible(d, c) {
					continue
				}
				eligible = true
				if disabled[t.Key+"|"+c.ID.String()] {
					continue
				}
				enabled = true
				for i := 0; i < 8 && g == nil; i++ {
					if x, ok := Generate(d, t, c, uuid.Nil, max(t.MinTier, 2), o, rng); ok {
						g = x
					}
				}
				if g != nil {
					return g, true, false
				}
			}
		}
	}
	return nil, eligible, eligible && !enabled
}

// checkAutoOverlap: DetectAutoOverlap with the tenant's switches; an AutoOverlapError unless there is no overlap
// or only a warning the creator confirmed.
func (e *Engine) checkAutoOverlap(ctx context.Context, tx pgx.Tx, tenant store.Tenant, dir *Directory, userID uuid.UUID, in CreateInput) error {
	return e.checkOverlap(ctx, tx, tenant.Settings.Shortcodes, dir, in.overlapWho(userID), in.Text, in.Category, in.ConfirmOverlap)
}

func (e *Engine) checkOverlap(ctx context.Context, tx pgx.Tx, shortcodes bool, dir *Directory, userID uuid.UUID, text, category string, confirmed bool) error {
	ov, err := e.detectOverlap(ctx, tx, shortcodes, dir, userID, text, category)
	if err != nil || ov == nil || (!ov.Hard && confirmed) {
		return err
	}
	return AutoOverlapError{Overlap: *ov}
}

// overlapCategory: company/family question suggestions are checked like general questions (the named people give
// the example, else the suggester).
func overlapCategory(category string) string {
	if category == CategoryCompany {
		return "general"
	}
	return category
}

func (e *Engine) detectOverlap(ctx context.Context, tx pgx.Tx, shortcodes bool, dir *Directory, userID uuid.UUID, text, category string) (*AutoOverlap, error) {
	if !MentionsAutoTopic(text, dir.Edition()) {
		return nil, nil // cheap path: no topic → no DB access
	}
	disabled, err := store.DisabledAutogen(ctx, tx)
	if err != nil {
		return nil, err
	}
	return DetectAutoOverlap(dir, userID, OverlapInput{Text: text, Category: overlapCategory(category), Shortcodes: shortcodes,
		Disabled: disabled}), nil
}

// CheckAutoOverlap: preflight for the question editors (own questions and suggestions with category "company";
// nil = no overlap).
func (e *Engine) CheckAutoOverlap(ctx context.Context, tenantID, userID uuid.UUID, in CreateInput) (*AutoOverlap, error) {
	in.Text = strings.TrimSpace(in.Text)
	tenant, err := store.GetTenant(ctx, e.DB.Sys, tenantID)
	if err != nil {
		return nil, err
	}
	var ov *AutoOverlap
	err = e.DB.InTenant(ctx, tenantID, func(tx pgx.Tx) error {
		dir, err := e.viewerDirByID(ctx, tx, tenantID, userID)
		if err != nil {
			return err
		}
		ov, err = e.detectOverlap(ctx, tx, tenant.Settings.Shortcodes, dir, in.overlapWho(userID), in.Text, in.Category)
		return err
	})
	return ov, err
}

// storedQuestionText: the source-language text of a stored question.
func storedQuestionText(q store.Question) string {
	if q.SourceLang == "en" && deref(q.TextEn) != "" {
		return deref(q.TextEn)
	}
	if t := deref(q.TextDe); t != "" {
		return t
	}
	return deref(q.TextEn)
}

// overlapSubject: whose question it is for the overlap check – the creator of an own question, the subject of an
// "about someone else" question or the suggester of a suggestion; uuid.Nil for admin-authored company questions
// (never checked).
func overlapSubject(q store.Question) uuid.UUID {
	if q.Category == CategoryOther {
		if q.SubjectPersonID == nil {
			return uuid.Nil
		}
		return *q.SubjectPersonID
	}
	if q.Category == CategoryCompany {
		if q.SuggestedByID == nil {
			return uuid.Nil
		}
		return *q.SuggestedByID
	}
	return q.CreatorID
}

// QuestionOverlaps: moderation view – the auto-question overlap of each listed own question and suggestion
// (admin-authored company questions and questions without one are missing), so moderators also see it for
// questions created before the check existed.
func (e *Engine) QuestionOverlaps(ctx context.Context, tx pgx.Tx, tenant store.Tenant, qs []store.Question) (map[uuid.UUID]*AutoOverlap, error) {
	out := map[uuid.UUID]*AutoOverlap{}
	var dir *Directory
	var disabled map[string]bool
	for _, q := range qs {
		text, who := storedQuestionText(q), overlapSubject(q)
		if text == "" || who == uuid.Nil {
			continue
		}
		if dir == nil {
			var err error
			if dir, err = e.Directory(ctx, tx, tenant.ID); err != nil {
				return nil, err
			}
		}
		if !MentionsAutoTopic(text, dir.Edition()) {
			continue
		}
		if disabled == nil {
			var err error
			if disabled, err = store.DisabledAutogen(ctx, tx); err != nil {
				return nil, err
			}
		}
		if ov := DetectAutoOverlap(dir, who, OverlapInput{Text: text, Category: overlapCategory(q.Category),
			Shortcodes: tenant.Settings.Shortcodes, Disabled: disabled}); ov != nil {
			out[q.ID] = ov
		}
	}
	return out, nil
}

// hardOverlap: the refusing overlap of a stored question (moderation job, also on the admin retry) – nil when there
// is none or only a warning.
func (e *Engine) hardOverlap(ctx context.Context, tenant store.Tenant, q store.Question) (*AutoOverlap, error) {
	var ov *AutoOverlap
	err := e.DB.InTenant(ctx, tenant.ID, func(tx pgx.Tx) error {
		m, err := e.QuestionOverlaps(ctx, tx, tenant, []store.Question{q})
		if x := m[q.ID]; err == nil && x != nil && x.Hard {
			ov = x
		}
		return err
	})
	return ov, err
}

var overlapSourceText = map[string][2]string{
	SourceFamilyTree: {"aus dem Stammbaum", "from the family tree"},
	SourceProfile:    {"aus dem Profil im Verzeichnis", "from the profile in the directory"},
	SourceOrgChart:   {"aus dem Organigramm", "from the org chart"},
}

// OverlapReason: the rejection reason of an overlap as text (de | en) – status reason and message to the
// creator/suggester.
func OverlapReason(ov AutoOverlap, lang string) string {
	src := overlapSourceText[ov.Source]
	if lang == "en" {
		s := "This is already asked automatically (data " + src[1] + "): “" + ov.ExampleEn + "”."
		if len(ov.SuggestionsEn) > 0 {
			s += " Better ask something only you know, e.g. “" + ov.SuggestionsEn[0] + "”"
		}
		return s
	}
	s := "Danach wird schon automatisch gefragt (Daten " + src[0] + "): „" + ov.ExampleDe + "“."
	if len(ov.SuggestionsDe) > 0 {
		s += " Frag lieber nach etwas, das nur du weißt, z. B. „" + ov.SuggestionsDe[0] + "“"
	}
	return s
}

// rejectionText: a stored rejection reason as a message to the creator/suggester (codes → text).
func rejectionText(reason, lang string) string {
	if reason == "image_not_checkable" {
		if lang == "en" {
			return "The image could not be checked automatically, so the question was rejected. Please try it without an image."
		}
		return "Das Bild konnte nicht automatisch geprüft werden, deshalb wurde die Frage abgelehnt. Versuch es bitte ohne Bild."
	}
	return reason
}

// sendRejectionMessage: system message (no author, staff side) with the reason in the question's moderation
// thread, so the creator or suggester sees why it was rejected (home page message card). body gets the recipient's
// language. Errors are only logged – the rejection itself is stored.
func (e *Engine) sendRejectionMessage(ctx context.Context, tenant store.Tenant, q store.Question, body func(lang string) string) {
	to := store.QuestionRecipient(q)
	if to == uuid.Nil {
		return
	}
	var unread int
	err := e.DB.InTenant(ctx, tenant.ID, func(tx pgx.Tx) error {
		lang := tenant.Settings.QuestionLang()
		if st, err := store.GetSettings(ctx, tx, to, tenant.ID); err == nil && (st.Locale == "de" || st.Locale == "en") {
			lang = st.Locale
		}
		if lang == "" {
			lang = "de"
		}
		if _, err := store.InsertQuestionMessage(ctx, tx, tenant.ID, q.ID, uuid.Nil, store.ReportMsgStaff, body(lang), store.QuestionMsgRejected); err != nil {
			return err
		}
		var err error
		unread, err = store.CountCreatorUnreadThreads(ctx, tx, to)
		return err
	})
	if err != nil {
		slog.WarnContext(ctx, "rejection message", "tenant", tenant.ID, "question", q.ID, "err", err)
		return
	}
	e.Hub.ToUser(ctx, to, realtime.Event{Type: "question_message", Data: map[string]any{"questionId": q.ID, "questionMessages": unread}})
}
