import { ArrowLeft, ArrowRight, Bell, BookOpen, Building2, CalendarDays, ChartNoAxesCombined, Check, CheckCheck, ChefHat, ChevronDown, ChevronLeft, ChevronRight, CircleAlert, CircleHelp, Info, ClipboardList, Clock, CreditCard, Gift, Globe, Heart, Inbox, LayoutDashboard, Leaf, LogOut, MapPin, Menu, MessageCircle, Minus, Package, Plus, Receipt, Repeat, Search, Settings, ShieldAlert, ShoppingBag, SlidersHorizontal, Sparkles, Star, Store, Ticket, Trash2, TrendingUp, User, Users, Utensils, Wallet, X, type LucideIcon } from "lucide-react";

const icons: Record<string, LucideIcon> = {
  "arrow-left": ArrowLeft, "arrow-right": ArrowRight, bell: Bell, "book-open": BookOpen,
  building: Building2, "building-2": Building2, calendar: CalendarDays, chart: ChartNoAxesCombined,
  check: Check, "check-check": CheckCheck, chef: ChefHat, "chef-hat": ChefHat,
  "chevron-down": ChevronDown, "chevron-left": ChevronLeft, "chevron-right": ChevronRight,
  info: Info, "circle-help": CircleHelp, "alert-triangle": CircleAlert, "circle-alert": CircleAlert, clipboard: ClipboardList, "clipboard-list": ClipboardList,
  clock: Clock, "credit-card": CreditCard, gift: Gift, globe: Globe, heart: Heart,
  inbox: Inbox, dashboard: LayoutDashboard, "layout-dashboard": LayoutDashboard, leaf: Leaf, "log-out": LogOut,
  "map-pin": MapPin, menu: Menu, message: MessageCircle, "message-circle": MessageCircle,
  minus: Minus, package: Package, plus: Plus, receipt: Receipt, repeat: Repeat, search: Search,
  settings: Settings, "shield-alert": ShieldAlert, "shopping-bag": ShoppingBag,
  sliders: SlidersHorizontal, sparkles: Sparkles, star: Star, store: Store, ticket: Ticket,
  trash: Trash2, "trending-up": TrendingUp, user: User, users: Users, utensils: Utensils, wallet: Wallet, close: X, x: X,
};

/** Decorative SVG; the enclosing control supplies its accessible name. */
export function Icon({ name, size = 20, className = "" }: { name: string; size?: number; className?: string }) {
  const Component = icons[name] ?? CircleAlert;
  return <Component size={size} strokeWidth={1.8} className={`dinevo-icon ${className}`} aria-hidden="true" focusable="false" />;
}
