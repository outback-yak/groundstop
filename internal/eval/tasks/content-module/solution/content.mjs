export const products = [
  { id: "dhaka-topi", name: "Dhaka Topi", price: 850, colours: ["red", "black"] },
  { id: "silk-scarf", name: "Silk Scarf", price: 2400, colours: ["teal"] },
  { id: "pashmina-shawl", name: "Pashmina Shawl", price: 12500, colours: ["maroon", "cream"] },
];
export function formatPrice(npr) {
  return `Rs ${String(npr).replace(/\B(?=(\d{3})+(?!\d))/g, ",")}`;
}
