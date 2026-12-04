export const MERCHANT_URL = 'https://dinevo-merchant.devcraft.my';
export const CUSTOMER_URL = 'https://dinevo.devcraft.my';

export const stages = [
  { name: 'Order in', icon: 'receipt', heading: 'A good service starts here.', description: 'An order is captured at the counter. Items and notes stay together, ready for the next handoff.', status: 'Order received', action: 'Send to kitchen' },
  { name: 'In the kitchen', icon: 'chef-hat', heading: 'One ticket. A clear next step.', description: 'The kitchen sees what to prepare, including the little details that make an order right.', status: 'Preparing order', action: 'Mark ready' },
  { name: 'Ready to serve', icon: 'check', heading: 'From the pass to the table.', description: 'A clear ready state brings the front of house and kitchen back into sync. Time to serve.', status: 'Ready for collection', action: 'Try it again' },
];

export const products = [
  { name: 'POS', icon: 'layout-dashboard', eyebrow: '01 / FRONT OF HOUSE', title: 'Less tapping.\nMore hospitality.', description: 'Give your counter a clear place to take orders, manage tables and keep service moving.', features: ['Orders and table service', 'Menu items and modifiers', 'A connected kitchen handoff'], visualTitle: 'A place for every table', visualCaption: 'Illustrative floor view', tiles: ['Table 01', 'Table 02', 'Table 03', 'Takeaway', 'Table 05', 'Table 06'] },
  { name: 'Kitchen', icon: 'chef-hat', eyebrow: '02 / BACK OF HOUSE', title: 'The right order.\nIn the right hands.', description: 'Keep incoming tickets and preparation states in view, so your team can focus on the food.', features: ['Readable kitchen tickets', 'Item notes in context', 'Preparation and ready states'], visualTitle: 'A clearer kitchen queue', visualCaption: 'Illustrative kitchen view', tiles: ['New order', 'Preparing', 'Ready', 'Item notes', 'Dine-in', 'Takeaway'] },
  { name: 'Growth', icon: 'leaf', eyebrow: '03 / BEYOND THE COUNTER', title: 'Make the next visit\nfeel familiar.', description: 'Bring your digital menu and customer touchpoints alongside the way you already run service.', features: ['Customer-facing ordering', 'Digital menu access', 'Merchant tools in one workspace'], visualTitle: 'Keep the connection going', visualCaption: 'Illustrative customer touchpoints', tiles: ['Discover', 'Browse menu', 'Order', 'Visit again', 'Your menu', 'Your brand'] },
];

export const faqs = [
  ['What is Dinevo?', 'Dinevo is a restaurant operations suite with dedicated workspaces for merchants, point of sale, kitchen service and customer ordering. This website introduces how those pieces fit together.'],
  ['Is the order demo connected to a restaurant?', 'No. It is an interactive illustration with sample items and states. It does not place an order, process payment or display live restaurant data.'],
  ['Where do I manage my restaurant?', 'Use Open merchant workspace to visit the merchant application. You can sign in there or review the registration options available in that app.'],
  ['Can customers order online?', 'The customer ordering site is separate from this page. Choose Explore customer ordering to visit it; available restaurants and menus are managed in the live application.'],
  ['Where can I find pricing and setup details?', 'This page does not publish plan prices or promise a particular setup. Open the merchant application to review the options currently available for your business.'],
];
