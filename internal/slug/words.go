package slug

// adjectives and nouns are the word lists Generate draws from. Every word is
// lowercase, hyphen free and family friendly, so any pair passes Validate.

var adjectives = []string{
	"brave", "calm", "clever", "cosmic", "crisp", "daring", "eager", "fancy", "gentle", "golden",
	"happy", "humble", "jolly", "keen", "kind", "lively", "lucky", "mellow", "merry", "mighty",
	"nimble", "noble", "plucky", "proud", "quick", "quiet", "rapid", "rosy", "sharp", "shiny",
	"silent", "silver", "smart", "snug", "sunny", "swift", "tidy", "vivid", "warm", "witty",
	"amber", "azure", "bold", "bright", "brisk", "bubbly", "cheery", "chilly", "cozy", "dandy",
	"dapper", "dashing", "deep", "deft", "dewy", "dreamy", "driven", "dusky", "earnest", "easy",
	"elated", "electric", "elegant", "endless", "epic", "even", "exact", "fabled", "fair", "faithful",
	"famous", "fearless", "feisty", "festive", "fiery", "fine", "firm", "fleet", "floral", "fluent",
	"fluffy", "fond", "fragrant", "free", "fresh", "friendly", "frosty", "funny", "fuzzy", "gallant",
	"glad", "gleaming", "glossy", "glowing", "graceful", "grand", "grassy", "great", "green", "groovy",
	"hardy", "hearty", "hidden", "honest", "hopeful", "ideal", "jaunty", "jovial", "joyful", "jubilant",
	"lavish", "leafy", "legendary", "light", "limber", "lofty", "loyal", "lunar", "lush", "magical",
	"majestic", "mild", "minty", "misty", "modest", "neat", "new", "nifty", "nutty", "open",
	"pastel", "patient", "peaceful", "peppy", "perky", "placid", "playful", "pleasant", "polar", "polished",
	"prime", "pristine", "prompt", "pure", "purple", "radiant", "rare", "ready", "regal", "rested",
	"rich", "rugged", "rustic", "sable", "sandy", "scarlet", "serene", "shady", "simple", "sleek",
	"slender", "smiling", "smooth", "snappy", "snowy", "soaring", "soft", "solar", "solid", "sparkly",
	"spirited", "spry", "steady", "stellar", "stony", "stout", "sturdy", "sublime", "subtle", "sunlit",
	"sweet", "tender", "thrifty", "tranquil", "true", "trusty", "upbeat", "urban", "valiant", "velvety",
	"verdant", "violet", "wandering", "wavy", "whimsical", "wild", "willing", "windy", "wise", "woven",
}

var nouns = []string{
	"otter", "falcon", "maple", "river", "comet", "harbor", "meadow", "pebble", "willow", "beacon",
	"canyon", "cedar", "coral", "dune", "ember", "fjord", "glacier", "grove", "island", "lagoon",
	"lantern", "marble", "nebula", "orchid", "pine", "prairie", "quartz", "reef", "saddle", "summit",
	"tundra", "valley", "walrus", "yak", "zephyr", "badger", "bison", "crane", "dolphin", "heron",
	"ibis", "jaguar", "koala", "lemur", "moose", "newt", "osprey", "puffin", "quail", "raven",
	"acorn", "alcove", "anchor", "anthem", "arbor", "archer", "arrow", "aspen", "atlas", "aurora",
	"avenue", "bamboo", "banjo", "basin", "bayou", "beehive", "beetle", "bell", "birch", "blossom",
	"bluff", "bramble", "breeze", "bridge", "brook", "bugle", "buttercup", "cabin", "cactus", "camel",
	"candle", "caravan", "cascade", "castle", "cavern", "chalet", "chestnut", "chime", "cinder", "cirrus",
	"clover", "cobble", "cocoa", "compass", "condor", "cottage", "cove", "cricket", "crocus", "crystal",
	"cypress", "daisy", "delta", "dingo", "dogwood", "drift", "eagle", "echo", "elk", "estuary",
	"fable", "fawn", "feather", "fennel", "fern", "ferry", "finch", "firefly", "flint", "flute",
	"forest", "fountain", "fox", "galaxy", "garden", "gazelle", "geyser", "ginger", "glade", "gopher",
	"granite", "gull", "hamlet", "harvest", "hazel", "hedge", "hollow", "horizon", "jasmine", "juniper",
	"kestrel", "kettle", "lark", "laurel", "ledge", "lighthouse", "lily", "lynx", "magnolia", "mango",
	"manor", "marsh", "mesa", "meteor", "mint", "mist", "moon", "moss", "mountain", "mustang",
	"narwhal", "oasis", "oak", "ocean", "opal", "orbit", "orchard", "owl", "palm", "panda",
	"parsley", "pavilion", "peak", "pelican", "penguin", "petal", "pier", "pillar", "planet", "plateau",
	"pollen", "pond", "poppy", "portal", "pumpkin", "rabbit", "rainbow", "ranger", "redwood", "ridge",
	"robin", "sapling", "sequoia", "shore", "sparrow", "spruce", "starling", "stream", "thicket", "thistle",
}
