// Names of the easter egg's emojis (label under the mouse); [German, English]. Unknown emoji: no label.
const NAMES: Record<string, [string, string]> = {
  "🎉": ["Konfetti", "Party popper"], "😄": ["Strahlemann", "Big grin"], "🥳": ["Partygesicht", "Party face"], "💖": ["Herz", "Heart"],
  "⭐": ["Stern", "Star"], "🎈": ["Luftballon", "Balloon"], "🦄": ["Einhorn", "Unicorn"], "🍀": ["Glücksklee", "Four-leaf clover"],
  "🌈": ["Regenbogen", "Rainbow"], "✨": ["Glitzer", "Sparkles"], "🍕": ["Pizza", "Pizza"], "🎊": ["Konfettiball", "Confetti ball"],
  "😎": ["Cool", "Cool"], "🐣": ["Küken", "Chick"], "🌻": ["Sonnenblume", "Sunflower"], "🍩": ["Donut", "Doughnut"], "🚀": ["Rakete", "Rocket"],
  "🎵": ["Note", "Note"], "🐙": ["Krake", "Octopus"], "🍓": ["Erdbeere", "Strawberry"], "💫": ["Sternschnuppe", "Dizzy star"],
  "🤩": ["Sternenaugen", "Star-struck"], "🐳": ["Wal", "Whale"], "🧁": ["Cupcake", "Cupcake"], "🎁": ["Geschenk", "Present"],
  "🌟": ["Leuchtstern", "Glowing star"], "🧑‍🚀": ["Astronaut", "Astronaut"], "🐧": ["Pinguin", "Penguin"], "🦊": ["Fuchs", "Fox"],
  "🐼": ["Panda", "Panda"], "🐸": ["Frosch", "Frog"], "🦋": ["Schmetterling", "Butterfly"], "🌵": ["Kaktus", "Cactus"],
  "🍉": ["Wassermelone", "Watermelon"], "🍒": ["Kirschen", "Cherries"], "🥨": ["Brezel", "Pretzel"], "🎸": ["Gitarre", "Guitar"],
  "🎮": ["Gamepad", "Gamepad"], "🪐": ["Saturn", "Saturn"], "🌙": ["Mond", "Moon"], "☀️": ["Sonne", "Sun"], "⚡": ["Blitz", "Lightning"],
  "🔥": ["Feuer", "Fire"], "💎": ["Diamant", "Diamond"], "👑": ["Krone", "Crown"], "🎩": ["Zylinder", "Top hat"], "🦖": ["T-Rex", "T. rex"],
  "🐢": ["Schildkröte", "Turtle"], "🦩": ["Flamingo", "Flamingo"], "🍿": ["Popcorn", "Popcorn"], "🥑": ["Avocado", "Avocado"],
  "🍦": ["Softeis", "Ice cream"], "🎯": ["Volltreffer", "Bullseye"], "🛸": ["Ufo", "UFO"], "🏆": ["Pokal", "Trophy"], "🧸": ["Teddy", "Teddy bear"],
  "🪅": ["Piñata", "Piñata"], "🐝": ["Biene", "Bee"], "🌸": ["Kirschblüte", "Cherry blossom"], "🍄": ["Pilz", "Mushroom"],
  "😺": ["Katze", "Cat"], "🤖": ["Roboter", "Robot"], "👾": ["Space Invader", "Space invader"], "🎃": ["Kürbis", "Pumpkin"],
  "🍾": ["Sekt", "Bubbly"], "👏": ["Applaus", "Applause"],
};

export const emojiName = (emoji: string, locale: string) => { const n = NAMES[emoji]; return n ? (locale.startsWith("de") ? n[0] : n[1]) : ""; };
