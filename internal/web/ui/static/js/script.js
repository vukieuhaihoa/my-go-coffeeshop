function initApp() {
  const app = {
    url: '',
    time: null,
    activeMenu: 'pos',
    moneys: [1, 5, 10, 20, 50, 100],
    itemTypes: [],
    keyword: "",
    cart: [],
    orders: [],
    lineItems: [],
    cash: 0,
    change: 0,
    isProductPage: true,
    isShowModalReceipt: false,
    receiptNo: null,
    receiptDate: null,
    async loadApp() {
      const response = await fetch("/api/config")
      const data = await response.json();
      this.url = data.proxyUrl;

      this.loadProducts();
    },
    async loadProducts() {
      const response = await fetch(`${this.url}/v1/api/item-types`)
      const data = await response.json();
      this.itemTypes = data.itemTypes;
      console.log("itemTypes loaded", this.itemTypes);
    },
    async loadOrders() {
      this.orders = [];
      this.lineItems = [];
      const response = await fetch(`${this.url}/v1/api/orders?limit=20`)
      const data = await response.json();
      this.orders = data.orders;
      console.log("orders loaded", this.orders);
    },
    async createOrder(order) {
      const response = await fetch(`${this.url}/v1/api/orders`, {
        method: 'POST',
        headers: {
          'Accept': 'application/json',
          'Content-Type': 'application/json'
        },
        body: JSON.stringify(order)
      })
      const data = await response.json();
      if (!response.ok) {
        throw new Error(data.message);
      }
      console.log("order created", data);
      return data;
    },
    filteredProducts() {
      const rg = this.keyword ? new RegExp(this.keyword, "gi") : null;
      return this.itemTypes.filter((p) => !rg || p.name.match(rg));
    },
    addToCart(product) {
      const index = this.findCartIndex(product);
      if (index === -1) {
        this.cart.push({
          productType: product.type,
          image: product.image,
          name: product.name,
          price: product.price,
          qty: 1,
        });
      } else {
        this.cart[index].qty += 1;
      }
      this.beep();
      this.updateChange();
    },
    findCartIndex(product) {
      return this.cart.findIndex((p) => p.productType === product.type);
    },
    addQty(item, qty) {
      const index = this.cart.findIndex((i) => i.productType === item.productType);
      if (index === -1) {
        return;
      }
      const afterAdd = item.qty + qty;
      if (afterAdd === 0) {
        this.cart.splice(index, 1);
        this.clearSound();
      } else {
        this.cart[index].qty = afterAdd;
        this.beep();
      }
      this.updateChange();
    },
    addCash(amount) {
      this.cash = (this.cash || 0) + amount;
      this.updateChange();
      this.beep();
    },
    getItemsCount() {
      return this.cart.reduce((count, item) => count + item.qty, 0);
    },
    updateChange() {
      this.change = this.cash - this.getTotalPrice();
    },
    updateCash(value) {
      // this.cash = parseFloat(value.replace(/[^0-9]+/g, ""));
      this.cash = value;
      this.updateChange();
    },
    getTotalPrice() {
      return this.cart.reduce(
        (total, item) => total + item.qty * item.price,
        0
      );
    },
    submitable() {
      return this.change >= 0 && this.cart.length > 0;
    },
    submit() {
      const time = new Date();
      this.isShowModalReceipt = true;
      this.receiptNo = `TWPOS-KS-${Math.round(time.getTime() / 1000)}`;
      this.receiptDate = this.dateFormat(time);
    },
    closeModalReceipt() {
      this.isShowModalReceipt = false;
    },
    dateFormat(date) {
      const formatter = new Intl.DateTimeFormat('id', { dateStyle: 'short', timeStyle: 'short' });
      return formatter.format(date);
    },
    numberFormat(number) {
      // return (number || "")
      //   .toString()
      //   .replace(/^0|\./g, "")
      //   .replace(/(\d)(?=(\d{3})+(?!\d))/g, "$1.");
      return number;
    },
    priceFormat(number) {
      return number ? `${this.numberFormat(number)}$` : `0$`;
    },
    resolveImage(image) {
      return `static/${image}`;
    },
    changeToProductPage() {
      this.loadProducts();
      this.isProductPage = true;
    },
    changeToOrderPage() {
      this.loadOrders();
      this.isProductPage = false;
    },
    clear() {
      this.cash = 0;
      this.cart = [];
      this.receiptNo = null;
      this.receiptDate = null;
      this.updateChange();
      this.clearSound();
    },
    beep() {
      this.playSound("static/sound/beep-29.mp3");
    },
    clearSound() {
      this.playSound("static/sound/button-21.mp3");
    },
    playSound(src) {
      const sound = new Audio();
      sound.src = src;
      sound.play();
      sound.onended = () => delete (sound);
    },
    async printAndProceed() {
      const receiptContent = document.getElementById('receipt-content');
      const titleBefore = document.title;
      const printArea = document.getElementById('print-area');

      printArea.innerHTML = receiptContent.innerHTML;
      document.title = this.receiptNo;

      // window.print();
      this.isShowModalReceipt = false;

      printArea.innerHTML = '';
      document.title = titleBefore;

      const baristaItems = [], kitchenItems = [];
      for (const c of this.cart) {
        // type 0-5 là đồ uống, 6-9 là đồ ăn (theo product). Mỗi ly, mỗi cái bánh là một món.
        const items = c.productType > 5 ? kitchenItems : baristaItems;
        for (let i = 0; i < c.qty; i++) {
          items.push({ itemType: c.name });
        }
      }

      try {
        await this.createOrder({
          orderSource: "ORDER_SOURCE_WEB",
          location: "LOCATION_ATLANTA",
          baristaItems,
          kitchenItems,
        });
      } catch (err) {
        alert(`Không đặt được order: ${err.message}`);
        return;
      }

      this.clear();
    }
  };

  return app;
}