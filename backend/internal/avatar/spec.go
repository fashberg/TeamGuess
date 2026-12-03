// Package avatar renders simple, original illustrated portrait avatars (pure Go, golang.org/x/image/vector)
// for the illustrated demo tenants (Hillcrest Paper Co., the Pickletons of Puddington): no real photos – each
// character gets a deterministic drawing described by a Spec (face shape, skin, hair, glasses, beard, clothes).
package avatar

// Styles
const (
	StyleFlat    = "flat"    // natural skin tones, flat illustration (paper demo)
	StyleCartoon = "cartoon" // cartoon look: big round eyes, outlines (toon demo)
)

// Spec describes one avatar. Colours are "#rrggbb" hex strings; empty strings pick sensible defaults.
type Spec struct {
	Style string // StyleFlat (default) | StyleCartoon
	Bg    string // background colour (default derived from Seed)
	Seed  string // stable seed for small variations (e.g. the character key)

	Face   string // face shape: "oval" (default) | "round" | "long" | "square" | "heart"
	Skin   string // skin colour (default: a warm light tone)
	Hair   string // hair style, see HairStyles
	HairC  string // hair colour
	Brows  string // "" normal | "thick" | "thin" | "angry" | "raised"
	Eyes   string // "" normal | "narrow" | "big" | "sleepy" | "wide"
	Mouth  string // "" smile | "grin" | "flat" | "smirk" | "open" | "frown"
	Nose   string // "" normal | "big" | "small" | "long"
	Lips   string // lipstick colour ("" none)
	Blush  bool   // rosy cheeks
	Freck  bool   // freckles
	Mole   bool   // small mole on the cheek
	Ears   string // "" normal | "big"
	Age    int    // > 55: subtle wrinkles; > 70: more (no other effect)
	Animal string // pet instead of a person: "dog" | "cat" (uses Bg, Seed, Style, Fur, Eyes)
	Fur    string // animal fur colour
	FurB   string // secondary fur colour (dog ears/spots, cat muzzle)
	Baby   bool   // toddler: smaller figure (zoomed out) and a pacifier over the mouth
	PacC   string // pacifier colour (default red)

	Glasses string // "" none | "round" | "square" | "rect" | "cateye" | "sun" (sunglasses) | "thick" (heavy black frames)
	GlassC  string // frame colour (default dark grey)
	Beard   string // "" none | "stubble" | "full" | "goatee" | "mustache" | "chin" (chin strap) | "five" (five-o'clock shadow, cartoon)
	BeardC  string // default = HairC

	Top      string // clothing: "suit" | "shirt" (collar shirt) | "polo" | "sweater" | "cardigan" | "tshirt" | "blouse" | "dress" | "vest" (high-vis/warehouse) | "turtleneck" | "labcoat" | "uniform"
	TopC     string // main clothing colour
	ShirtC   string // shirt under a suit/cardigan (default white)
	Tie      string // tie colour ("" none)
	Bow      bool   // bow tie instead of a tie
	Necklace string // necklace colour ("" none), e.g. pearls "#f4f1e8"
	Earrings string // earring colour ("" none)
	Hat      string // "" none | "cap" | "beanie" | "hardhat" | "chef" | "police"
	HatC     string // hat colour
}

// HairStyles: supported Spec.Hair values ("" = "short").
var HairStyles = []string{
	"bald", "bald_sides", // bald / bald top with hair at the sides (horseshoe)
	"buzz", "short", "side_part", "slick", "spiky", "curly_short", "receding", "combover", "flattop", "messy", "mohawk",
	"afro", "medium", "curly", "long", "long_straight", "bob", "pixie", "bun", "ponytail", "updo", "bangs", "wavy",
	"beehive", // tall beehive updo
	"spikes",  // star-shaped spikes
	"poodle",  // big bouffant blob
}
