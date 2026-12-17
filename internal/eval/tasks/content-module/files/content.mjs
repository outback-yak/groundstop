// Everything the shop page shows. Prices are in Nepali rupees.
export const products = [
  { id: "dhaka-topi", name: "Dhaka Topi", price: 850, colours: ["red", "black"] },
  { id: "silk-scarf", name: "Silk Scarf", price: 2400, colours: ["teal"] },
];

export function formatPrice(npr) {
  return `Rs ${npr}`;
}
