// TG团餐网 团餐平台（Vue3，无构建链）。
// 路由：#/  团列表 | #/groups/:id  团详情 | #/tables/:id  点餐 | #/wallet  钱包
const { createApp, ref, reactive, computed, onMounted } = Vue;

const TEMPLATE = `
<div class="wrap" :class="{ wide: !!route.view }">
  <div class="topbar">
    <span class="brand" @click="go('')">🍚 TG团餐网</span>
    <template v-if="me">
      <button class="btn tiny ghost" @click="go('restaurants')">餐厅</button>
      <button class="btn tiny ghost" @click="go('wallet')">钱包</button>
      <button class="btn tiny ghost" v-if="isLeader" @click="go('leader')">团主</button>
      <button class="btn tiny ghost" v-if="isOwner || me.is_admin" @click="go('owner')">店家</button>
      <button class="btn tiny ghost" @click="go('account')">账号</button>
      <button class="btn tiny ghost" @click="go('notifications')">🔔<span v-if="unread > 0"> {{ unread }}</span></button>
      <span class="spacer"></span>
      <span class="who">{{ me.user.display_name || '用户' }}<em v-if="me.roles.length"> · {{ me.roles.join('/') }}</em></span>
      <span class="bal">余额 {{ me.balance }}</span>
      <button class="btn tiny ghost" @click="logout">退出</button>
    </template>
    <template v-else>
      <span class="spacer"></span>
      <button class="btn tiny" @click="login">登入</button>
    </template>
  </div>

  <p v-if="error" class="error">{{ error }}</p>
  <p v-if="notice" class="notice">{{ notice }}</p>
  <div class="toast" :class="{ err: toastErr }" v-if="toast">{{ toast }}</div>

  <div v-if="loading" class="card center">加载中…</div>

  <div v-else-if="!me" class="card">
    <h1>🍚 TG团餐网</h1>
    <p class="hello">使用 Telegram 登录，开始团餐</p>
    <div ref="widgetEl" class="widget"></div>
    <p v-if="meta && meta.env === 'local'" class="devbox">
      <button class="btn" @click="devLogin">本地测试登录</button>
    </p>
  </div>

  <!-- 团列表 -->
  <div v-else-if="route.view === 'home'" class="card">
    <h2>我的团</h2>
    <ul class="list" v-if="groups.length">
      <li v-for="g in groups" :key="g.id" class="row link" @click="go('groups/' + g.id)">
        <span>{{ g.name }}</span>
        <span class="tag" v-if="g.is_leader">团主</span>
      </li>
    </ul>
    <p v-else class="muted">还没有加入任何团。可以自己创建一个，或在「餐厅」里选择正在拼团的餐桌申请加入（团主同意即可）。</p>
    <h3>创建团</h3>
    <div class="form">
      <label>团名<input v-model.trim="newGroupForm.name" placeholder="如 公司午餐团"></label>
      <label>桌名（默认次日午餐）<input v-model.trim="newGroupForm.table_name" placeholder="如 2026-09-22午餐"></label>
      <label>绑定 Telegram 群（可选）
        <select v-model.number="newGroupForm.telegram_chat_id">
          <option :value="0">不绑定（仅网站团）</option>
          <option v-for="g in telegramGroups" :key="g.telegram_chat_id" :value="g.telegram_chat_id">{{ g.title }}</option>
        </select>
      </label>
      <label>餐馆
        <select v-model.number="newGroupForm.restaurant_id">
          <option :value="0" disabled>请选择</option>
          <option v-for="r in restaurants" :key="r.id" :value="r.id">{{ r.name }}</option>
        </select>
      </label>
      <label>最少份数<input type="number" min="1" v-model.number="newGroupForm.min_quantity"></label>
      <label>截止时间<input type="datetime-local" v-model="newGroupForm.deadline"></label>
      <label>用餐日期<input type="date" v-model="newGroupForm.serve_date"></label>
      <label>餐别
        <select v-model="newGroupForm.meal_type">
          <option value="lunch">午餐</option>
          <option value="dinner">晚餐</option>
        </select>
      </label>
      <label>送餐地址<input v-model.trim="newGroupForm.delivery_address" placeholder="如 公司前台"></label>
      <div class="inline">
        <label>送餐时间<input v-model.trim="newGroupForm.delivery_time" placeholder="12:00"></label>
        <label>联系时间<input v-model.trim="newGroupForm.contact_time" placeholder="11:00-12:00"></label>
      </div>
      <div class="inline">
        <label>联系人<input v-model.trim="newGroupForm.contact_name" placeholder="张三"></label>
        <label>联系电话<input v-model.trim="newGroupForm.contact_phone" placeholder="09171234567"></label>
      </div>
      <button class="btn" @click="createGroup">创建</button>
    </div>
  </div>

  <!-- 团详情 -->
  <div v-else-if="route.view === 'group' && group" class="card">
    <p class="back"><a @click="go('')">← 我的团</a></p>
    <h2>{{ group.name }}</h2>
    <p class="muted">
      成员 {{ members.length }} 人
      <template v-if="group.is_leader"> · 成员在「餐厅 → 进行中的餐桌」里申请，你在「团主 → 加入申请」同意即可</template>
    </p>
    <div class="actions">
      <button class="btn tiny" @click="go('advance/' + group.id)">提前点餐</button>
    </div>
    <div v-if="group.is_leader" class="inline">
      <input v-model.trim="renameName" placeholder="改团名">
      <button class="btn tiny" @click="renameGroup">改名</button>
    </div>
    <div v-if="group.is_leader && groupDeletable" class="inline">
      <button class="btn tiny ghost" @click="deleteGroup">删除该团（已取消）</button>
    </div>
    <h3>餐桌</h3>
    <ul class="list" v-if="activeGroupTables.length">
      <li v-for="t in activeGroupTables" :key="t.id" class="row link" @click="go('tables/' + t.id)">
        <span>#{{ t.id }} {{ t.name }}</span>
        <span class="muted">{{ t.status_label }} · {{ t.total_quantity }}/{{ t.min_quantity }} 份</span>
      </li>
    </ul>
    <p v-if="!activeGroupTables.length && !historyGroupTables.length" class="muted">本团还没有餐桌。</p>
    <p v-else-if="!activeGroupTables.length" class="muted">暂无进行中餐桌。</p>
    <template v-if="historyGroupTables.length">
      <h3 class="toggle" @click="toggle('groupHistory')"><span class="caret">{{ collapsed.groupHistory ? '▸' : '▾' }}</span>历史餐桌（已结算/已取消）{{ historyGroupTables.length }}</h3>
      <ul class="list" v-show="!collapsed.groupHistory">
        <li v-for="t in historyGroupTables" :key="t.id" class="row link" @click="go('tables/' + t.id)">
          <span>#{{ t.id }} {{ t.name }}</span>
          <span class="muted">{{ t.status_label }} · {{ t.total_quantity }}/{{ t.min_quantity }} 份</span>
        </li>
      </ul>
    </template>
    <div v-if="group.is_leader">
      <h3>开桌</h3>
      <div class="form">
        <label>餐馆
          <select v-model.number="openForm.restaurant_id">
            <option :value="0" disabled>请选择</option>
            <option v-for="r in restaurants" :key="r.id" :value="r.id">{{ r.name }}</option>
          </select>
        </label>
        <label>桌名（留空自动）<input v-model.trim="openForm.name" placeholder="如 2026-09-22午餐"></label>
        <label>最少份数<input type="number" min="1" v-model.number="openForm.min_quantity"></label>
        <label>截止时间<input type="datetime-local" v-model="openForm.deadline"></label>
        <label>用餐日期<input type="date" v-model="openForm.serve_date"></label>
        <label>餐别
          <select v-model="openForm.meal_type">
            <option value="lunch">午餐</option>
            <option value="dinner">晚餐</option>
          </select>
        </label>
        <label>送餐地址<input v-model.trim="openForm.delivery_address" placeholder="如 公司前台"></label>
        <div class="inline">
          <label>送餐时间<input v-model.trim="openForm.delivery_time" placeholder="12:00"></label>
          <label>联系时间<input v-model.trim="openForm.contact_time" placeholder="11:00-12:00"></label>
        </div>
        <div class="inline">
          <label>联系人<input v-model.trim="openForm.contact_name" placeholder="张三"></label>
          <label>联系电话<input v-model.trim="openForm.contact_phone" placeholder="09171234567"></label>
        </div>
        <button class="btn" @click="openTable">开桌</button>
      </div>
    </div>
  </div>

  <!-- 提前点餐 -->
  <div v-else-if="route.view === 'advance' && advance.chatId" class="card wide">
    <p class="back"><a @click="go('groups/' + advance.chatId)">← 返回团</a></p>
    <h2>提前点餐</h2>
    <p class="muted">一次配置本周工作日午餐；团主开桌时自动下单。只能在网站操作。</p>

    <div class="inline">
      <button class="btn tiny" :class="{ ghost: advance.weekStart !== advance.currentWeek }"
        @click="switchAdvanceWeek(advance.currentWeek)">本周</button>
      <button class="btn tiny" :class="{ ghost: advance.weekStart !== advance.nextWeek }"
        :disabled="!advance.allowNext" @click="switchAdvanceWeek(advance.nextWeek)">下周</button>
    </div>
    <p class="muted">{{ advance.weekLabel }} {{ advance.weekStart }} ~ {{ advance.weekEnd }}</p>

    <label>餐厅
      <select v-model.number="advForm.restaurant_id" @change="loadAdvanceRestaurant">
        <option :value="0" disabled>请选择</option>
        <option v-for="r in advance.restaurants" :key="r.id" :value="r.id">{{ r.name }}</option>
      </select>
    </label>
    <p class="muted">
      可用余额 {{ advance.balance }}；本次预计 {{ advTotal }}
      <span v-if="advInsufficient" class="neg"> · 余额不足</span>
    </p>

    <p v-if="!advance.editable" class="muted">该周不可编辑，只能查看已保存的计划状态。</p>

    <div v-if="advance.editable && advance.menu.length" class="adv-matrix-wrap">
      <table class="adv-matrix">
        <thead>
          <tr>
            <th>菜品</th>
            <th v-for="d in advance.days" :key="d.serve_date">
              {{ d.label }}<br><small>{{ d.serve_date.slice(5) }}</small>
            </th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="m in advance.menu" :key="m.id">
            <td class="adv-dish">{{ m.seq }}. {{ m.name }} <em>{{ m.price }}/{{ m.unit }}</em></td>
            <td v-for="d in advance.days" :key="d.serve_date">
              <input type="number" min="0" :disabled="!d.selectable || advDayLocked(d.serve_date)"
                v-model.number="advForm.qty[d.serve_date + ':' + m.id]">
            </td>
          </tr>
        </tbody>
      </table>
    </div>
    <p v-else-if="advance.editable" class="muted">该餐馆暂无菜品。</p>

    <div v-if="advance.editable" class="form inset">
      <label class="check">
        <input type="checkbox" v-model="advForm.authorize">
        我授权团主在「{{ advRestaurantName }}」开桌时自动提交以上点餐
      </label>
      <button class="btn" :disabled="!advForm.authorize || advInsufficient" @click="saveAdvance">保存提前点餐</button>
      <p class="muted">余额只做校验，不预扣；取消计划后不再占用。</p>
    </div>

    <div v-if="advance.authorization && advance.authorization.status === 'active'" class="inline">
      <button class="btn tiny ghost" @click="revokeAdvanceAuth">撤销自动下单授权</button>
    </div>

    <h3>已保存的计划</h3>
    <ul class="list" v-if="advance.plans.length">
      <li v-for="p in advance.plans" :key="p.id" class="adv-plan">
        <div class="row">
          <span>{{ p.restaurant_name }} · {{ p.total_amount }}</span>
          <span class="qtybox">
            <span class="muted">{{ p.status === 'active' ? '生效中' : '已取消' }}</span>
            <button class="btn tiny ghost" v-if="p.status === 'active'" @click="cancelAdvancePlan(p.id)">取消计划</button>
          </span>
        </div>
        <ul class="list">
          <li v-for="d in p.days" :key="d.id" class="row adv-day-row">
            <span>
              {{ d.weekday_label }} {{ d.serve_date.slice(5) }} · {{ d.status_label }}
              <template v-if="d.applied_table_id"> · 餐桌 #{{ d.applied_table_id }}</template>
              <em v-if="d.fail_reason" class="neg">{{ d.fail_reason }}</em>
            </span>
            <span class="qtybox">
              <span class="muted">{{ d.total_qty }} 份 · {{ d.total_amount }}</span>
              <button class="btn tiny" v-if="d.status === 'failed'" @click="retryAdvanceDay(d.id)">重试</button>
            </span>
          </li>
        </ul>
      </li>
    </ul>
    <p v-else class="muted">本周还没有提前点餐计划。</p>
  </div>

  <!-- 餐桌点餐 -->
  <div v-else-if="route.view === 'table' && detail" class="card wide">
    <p class="back"><a @click="go('groups/' + detail.table.chat_id)">← 返回团</a></p>
    <h2>#{{ detail.table.id }} {{ detail.table.name }}</h2>
    <p class="muted">
      {{ detail.restaurant.name }}<template v-if="detail.restaurant.order_contact"> · 下单联络人 {{ detail.restaurant.order_contact }}</template>
      · <span class="tag">{{ detail.table.status_label }}</span>
      · {{ detail.summary.quantity }}/{{ detail.table.min_quantity }} 份
      <template v-if="detail.table.serve_date"> · 用餐 {{ detail.table.serve_date }}</template>
      <template v-if="detail.table.meal_type_label"> · {{ detail.table.meal_type_label }}</template>
      <template v-if="detail.table.deadline"> · 截止 {{ fmtTime(detail.table.deadline) }}</template>
    </p>
    <p class="error" v-if="overLimit">⚠️ 当前已欠费，不能参与团餐，请先充值后再点餐。</p>
    <p class="muted" v-if="meta && meta.bot_username">
      点餐回执会发到你的 Telegram。若收不到，请先点
      <a :href="'https://t.me/' + meta.bot_username" target="_blank" rel="noopener">@{{ meta.bot_username }}</a>
      私聊一句（发送 /start）后再点餐。
    </p>
    <div v-if="!detail.membership.is_member" class="form inset">
      <p class="muted">
        <template v-if="detail.membership.join_status === 'pending'">⏳ 已提交加入申请。也可以直接点餐，成功点餐后自动入团。</template>
        <template v-else-if="detail.membership.join_status === 'rejected'">申请曾被拒绝。也可以直接点餐，成功点餐后自动入团。</template>
        <template v-else>可以直接在本桌点餐，成功点餐后自动加入本团，无须团主审批。</template>
      </p>
      <button class="btn" v-if="detail.membership.join_status !== 'pending'" @click="joinTable">申请加入本团</button>
    </div>
    <div class="actions" v-if="detail.can.manage">
      <button class="btn tiny" v-if="detail.can.order" @click="closeTable">提前截单并下单</button>
      <button class="btn tiny ghost" v-if="detail.can.order" @click="extendTable">延期</button>
      <button class="btn tiny" v-if="reopenable" @click="reopenTable">重开</button>
      <button class="btn tiny" v-if="detail.table.status === 'serving'" @click="settleTable">结算扣款</button>
      <button class="btn tiny ghost" v-if="detail.table.status === 'settled'" @click="refundTable">退款</button>
      <button class="btn tiny ghost" v-if="canResend" @click="resendOrder">重发订单</button>
      <button class="btn tiny ghost" v-if="detail.table.status !== 'cancelled'" @click="cancelTable">取消餐桌</button>
    </div>
    <div v-if="detail.can.manage" class="form inset">
      <label>新截止时间<input type="datetime-local" v-model="tableAction.deadline"></label>
      <label v-if="reopenable">新门槛（0=不变）<input type="number" min="0" v-model.number="tableAction.min_quantity"></label>
    </div>
    <div v-if="detail.can.manage" class="form inset">
      <p class="muted">送餐信息（发给店主的订单会带上，留空会显示成「-」）</p>
      <label>送餐地址<input v-model.trim="deliveryForm.delivery_address" placeholder="如 公司前台"></label>
      <div class="inline">
        <label>送餐时间<input v-model.trim="deliveryForm.delivery_time" placeholder="12:00"></label>
        <label>联系时间<input v-model.trim="deliveryForm.contact_time" placeholder="11:00-12:00"></label>
      </div>
      <div class="inline">
        <label>联系人<input v-model.trim="deliveryForm.contact_name" placeholder="张三"></label>
        <label>联系电话<input v-model.trim="deliveryForm.contact_phone" placeholder="09171234567"></label>
      </div>
      <button class="btn tiny" @click="saveDelivery">保存送餐信息</button>
    </div>
    <h3>我的点单</h3>
    <ul class="list" v-if="detail.my_items.length">
      <li v-for="it in detail.my_items" :key="it.menu_item_id" class="row">
        <span>{{ it.name }} ×{{ it.quantity }} = {{ it.line_total }}<template v-if="it.note"> · 菜码 {{ it.note }}</template></span>
        <button class="btn tiny ghost" @click="cancelItem(it.menu_item_id)">取消</button>
      </li>
    </ul>
    <p v-else class="muted">还没点餐。</p>
    <div v-if="detail.can.reorder" class="form inset">
      <p class="muted">已下单未结算：可「换餐」覆盖你的全部点单为一道菜。</p>
      <label>菜品
        <select v-model.number="reorder.item_id">
          <option value="0" disabled>请选择</option>
          <option v-for="m in detail.menu" :key="m.id" :value="m.id">{{ m.seq }}. {{ m.name }} - {{ m.price }}/{{ m.unit }}</option>
        </select>
      </label>
      <label>份数<input type="number" min="1" v-model.number="reorder.qty"></label>
      <button class="btn" @click="doReorder">换餐</button>
    </div>
    <div v-if="detail.daily_menu" class="form inset daily-order">
      <h3>每日套餐点餐（{{ detail.daily_menu.meal_label }}）</h3>
      <label>套餐
        <select v-model.number="dailyOrder.menu_item_id" @change="resetDailySelection">
          <option v-for="s in dailySets" :key="s.id" :value="s.id">{{ s.name }} · {{ s.price }}/{{ s.unit }}</option>
        </select>
      </label>
      <p class="muted" v-if="selectedDailySet">
        需选 {{ dailyReq.meat }} 荤 + {{ dailyReq.veg }} 素；
        已选 {{ dailyOrder.meat.length }}/{{ dailyReq.meat }} 荤、{{ dailyOrder.veg.length }}/{{ dailyReq.veg }} 素
      </p>
      <div class="daily-group">
        <b>荤菜</b>
        <button type="button" class="chip" v-for="o in dailyMeatOptions" :key="o.code"
          :class="{ sel: dailyOrder.meat.includes(o.code) }" :disabled="!detail.can.order"
          @click="toggleDaily(o, 'meat')">{{ o.code }} {{ o.name }}</button>
      </div>
      <div class="daily-group">
        <b>素菜</b>
        <button type="button" class="chip" v-for="o in dailyVegOptions" :key="o.code"
          :class="{ sel: dailyOrder.veg.includes(o.code) }" :disabled="!detail.can.order"
          @click="toggleDaily(o, 'veg')">{{ o.code }} {{ o.name }}</button>
      </div>
      <div class="inline" v-if="detail.can.order">
        <label>份数<input type="number" min="1" v-model.number="dailyOrder.qty"></label>
        <button class="btn" :disabled="!dailyReady || overLimit" @click="orderDaily">点餐</button>
      </div>
      <p v-else class="muted">当前不可点餐</p>
    </div>
    <template v-if="!detail.daily_menu">
      <h3 class="toggle" @click="toggle('menu')"><span class="caret">{{ collapsed.menu ? '▸' : '▾' }}</span>菜单</h3>
      <div v-show="!collapsed.menu">
        <ul class="list menu" v-if="detail.menu.length">
          <li v-for="m in detail.menu" :key="m.id" class="row">
            <span class="dish">{{ m.seq }}. {{ m.name }} <em>{{ m.price }}/{{ m.unit }}</em></span>
            <span class="qtybox" v-if="detail.can.order || detail.can.supplement">
              <input type="number" min="1" v-model.number="qty[m.id]">
              <button class="btn tiny" :disabled="submitting[m.id] || overLimit" @click="order(m.id, m.name)">{{ submitting[m.id] ? '提交中…' : '点餐' }}</button>
            </span>
          </li>
        </ul>
        <p v-else class="muted">该餐馆暂无菜品。</p>
      </div>
    </template>
    <h3>本桌汇总</h3>
    <p class="muted">{{ detail.summary.quantity }} 份 · 合计 {{ detail.summary.grand_total }}<template v-if="detail.summary.free_rice"> · 赠送米饭 {{ detail.summary.free_rice }} 份</template></p>
    <ul class="list" v-if="detail.summary.dishes.length">
      <li v-for="d in detail.summary.dishes" :key="d.name" class="row">
        <span>{{ d.name }}</span><span class="muted">×{{ d.quantity }} {{ d.unit }} = {{ d.amount }}</span>
      </li>
    </ul>
    <ul class="list" v-if="detail.summary.persons.length">
      <li v-for="p in detail.summary.persons" :key="p.user_id" class="row">
        <span>{{ p.display_name }}</span><span class="muted">{{ p.total }}</span>
      </li>
    </ul>
  </div>

  <!-- 账号与 API Token -->
  <div v-else-if="route.view === 'account'" class="card">
    <p class="back"><a @click="go('')">← 我的团</a></p>
    <h2>账号</h2>
    <ul class="list">
      <li class="row"><span>昵称</span><span>{{ me.user.display_name || '-' }}</span></li>
      <li class="row"><span>Telegram ID</span><span>{{ me.user.telegram_user_id }}</span></li>
      <li class="row" v-if="me.user.phone"><span>手机</span><span>{{ me.user.phone }}</span></li>
      <li class="row"><span>角色</span><span>{{ me.roles.length ? me.roles.join(' / ') : '普通成员' }}</span></li>
      <li class="row">
        <span>余额</span>
        <span :class="{ neg: me.balance && me.balance.charAt(0) === '-' }">
          {{ me.balance }}<em v-if="me.wallet_count"> · {{ me.wallet_count }} 个钱包</em>
        </span>
      </li>
      <li class="row" v-if="me.user.created_at"><span>注册时间</span><span>{{ fmtTime(me.user.created_at) }}</span></li>
    </ul>

    <h3>API Token</h3>
    <p class="muted">用于外部系统调用点餐 API。请妥善保管；泄露后请立即重新生成。</p>
    <div v-if="apiToken.configured">
      <input :value="apiToken.token" readonly @focus="$event.target.select()">
      <p class="muted" v-if="apiToken.updated_at">更新时间：{{ fmtTime(apiToken.updated_at) }}</p>
      <p class="muted" v-if="apiToken.last_used_at">最近使用：{{ fmtTime(apiToken.last_used_at) }}</p>
    </div>
    <p v-else class="muted">尚未生成 API Token。</p>
    <div class="actions">
      <button class="btn" @click="generateAPIToken">{{ apiToken.configured ? '重新生成' : '生成 Token' }}</button>
      <button class="btn tiny ghost" v-if="apiToken.configured" @click="deleteAPIToken">删除 Token</button>
    </div>
    <p class="muted">调用方式：<code>POST /api/v1/orders</code>，请求头 <code>Authorization: Bearer &lt;token&gt;</code>。</p>
  </div>

  <!-- 钱包 -->
  <div v-else-if="route.view === 'wallet'" class="card wide">
    <p class="back"><a @click="go('')">← 我的团</a></p>
    <h2>钱包</h2>

    <h3>余额</h3>
    <ul class="list" v-if="wallets.length">
      <li v-for="w in wallets" :key="w.id" class="row">
        <span>{{ w.leader_name }}</span>
        <span :class="{ 'neg': w.overdrawn }">{{ w.balance }}<em v-if="w.overdrawn"> 欠费</em></span>
      </li>
    </ul>
    <p v-else class="muted">还没有余额记录，点一次餐或充值后会建立。</p>

    <h3>充值</h3>
    <div class="form">
      <label>团主 / 团
        <select v-model.number="topupForm.leader_user_id" @change="loadAccounts">
          <option value="0" disabled>请选择</option>
          <option v-for="o in leaderOptions" :key="o.leader_id" :value="o.leader_id">{{ o.label }}</option>
        </select>
      </label>
      <div v-if="accounts.length" class="accounts">
        <div v-for="a in accounts" :key="a.method" class="acct">
          <b>{{ a.label }}</b>
          <span v-if="a.account"> 账号：{{ a.account }}</span>
          <span v-if="a.account_name">（{{ a.account_name }}）</span>
          <div v-if="a.qr_url"><img :src="a.qr_url" class="qr"></div>
          <div v-if="a.note" class="muted">{{ a.note }}</div>
        </div>
      </div>
      <div class="inline">
        <label>方式
          <select v-model="topupForm.method">
            <option value="gcash">Gcash</option>
            <option value="cash">现金</option>
          </select>
        </label>
        <label>金额<input type="number" min="0.01" step="0.01" v-model="topupForm.amount"></label>
      </div>
      <label>备注<input v-model.trim="topupForm.note" placeholder="可留空"></label>
      <label>转账凭证（PNG/JPG）<input type="file" ref="proofInput" accept="image/png,image/jpeg"></label>
      <button class="btn" @click="submitTopup">提交充值</button>
    </div>

    <h3 class="toggle" @click="toggle('topups')"><span class="caret">{{ collapsed.topups ? '▸' : '▾' }}</span>我的充值</h3>
    <div v-show="!collapsed.topups">
      <ul class="list" v-if="topups.length">
        <li v-for="t in topups" :key="t.id" class="row">
          <span>#{{ t.id }} {{ t.method_label }} {{ t.amount }}</span>
          <span class="muted">{{ t.status_label }}<template v-if="t.reject_reason"> · {{ t.reject_reason }}</template></span>
        </li>
      </ul>
      <p v-else class="muted">暂无充值记录。</p>
    </div>

    <h3 class="toggle" @click="toggle('bills')"><span class="caret">{{ collapsed.bills ? '▸' : '▾' }}</span>我的账单</h3>
    <div v-show="!collapsed.bills">
      <ul class="list" v-if="bills.length">
        <li v-for="b in bills" :key="b.id" class="row">
          <span>{{ b.table_name }}</span><span class="muted">{{ b.amount }} · {{ b.status_label }}</span>
        </li>
      </ul>
      <p v-else class="muted">暂无账单。</p>
    </div>

    <h3 class="toggle" @click="toggle('txs')"><span class="caret">{{ collapsed.txs ? '▸' : '▾' }}</span>我的流水</h3>
    <div v-show="!collapsed.txs">
      <ul class="list" v-if="txs.length">
        <li v-for="t in txs" :key="t.id" class="row">
          <span>{{ t.type_label }} {{ t.amount }}</span>
          <span class="muted">余额 {{ t.balance_after }} · {{ fmtTime(t.created_at) }}</span>
        </li>
      </ul>
      <p v-else class="muted">暂无流水。</p>
    </div>
  </div>

  <!-- 餐厅列表 -->
  <div v-else-if="route.view === 'restaurants'" class="card">
    <p class="back"><a @click="go('')">← 我的团</a></p>
    <h2>餐厅</h2>
    <ul class="list" v-if="restaurants.length">
      <li v-for="r in restaurants" :key="r.id" class="row link" @click="go('restaurants/' + r.id)">
        <span>{{ r.name }}</span>
        <span class="muted">{{ r.open_tables }} 桌拼团中</span>
      </li>
    </ul>
    <p v-else class="muted">暂无已认领的餐厅。</p>
  </div>

  <!-- 餐厅详情：菜单 + 正在拼团的餐桌 -->
  <div v-else-if="route.view === 'restaurant' && restaurant" class="card wide">
    <p class="back"><a @click="go('restaurants')">← 餐厅</a></p>
    <h2>{{ restaurant.restaurant.name }}</h2>
    <p class="muted" v-if="restaurant.restaurant.address || restaurant.restaurant.phone">
      {{ restaurant.restaurant.address }}<template v-if="restaurant.restaurant.phone"> · {{ restaurant.restaurant.phone }}</template>
    </p>
    <p class="muted" v-if="restaurant.restaurant.order_contact">下单联络人：{{ restaurant.restaurant.order_contact }}</p>
    <h3>正在拼团的餐桌</h3>
    <ul class="list" v-if="restaurant.tables.length">
      <li v-for="t in restaurant.tables" :key="t.id" class="row link" @click="go('tables/' + t.id)">
        <span>{{ t.name }}</span>
        <span class="muted">
          <template v-if="!t.is_member">{{ t.join_status === 'pending' ? '待团主同意' : '申请加入' }} · </template>
          {{ t.total_quantity }}/{{ t.min_quantity }} 份 · 截止 {{ fmtTime(t.deadline) }}
        </span>
      </li>
    </ul>
    <p v-else class="muted">你所在的团当前没有该餐馆的拼团。</p>
    <h3>菜单</h3>
    <ul class="list menu" v-if="restaurant.menu.length">
      <li v-for="m in restaurant.menu" :key="m.id" class="row">
        <span class="dish">{{ m.seq }}. {{ m.name }} <em>{{ m.price }}/{{ m.unit }}</em></span>
      </li>
    </ul>
    <p v-else class="muted">该餐馆暂无菜品。</p>
  </div>

  <!-- 店家后台 -->
  <div v-else-if="route.view === 'owner' && owner.info" class="card wide">
    <p class="back"><a @click="go('')">← 我的团</a></p>
    <h2>店家后台 · {{ owner.info.name }}</h2>
    <p class="muted">在售 {{ owner.activeCount }} 道 · 拼团中 {{ owner.info.open_tables }} 桌</p>

    <div class="form inset">
      <b>下单联络人</b>
      <p class="muted">团餐成功后展示给团主和成员，例如 @zjf688。留空或填 - 可清除。</p>
      <label>Telegram 用户名<input v-model.trim="ownerContact.order_contact" placeholder="@zjf688"></label>
      <button class="btn tiny" @click="saveOwnerContact">保存联络人</button>
    </div>

    <div v-if="owner.list.length > 1" class="inline">
      <label>选择餐馆
        <select :value="owner.selrid" @change="selectRestaurant($event.target.value)">
          <option v-for="r in owner.list" :key="r.id" :value="r.id">{{ r.name }}（{{ r.open_tables }} 桌拼团中）</option>
        </select>
      </label>
    </div>

    <h3 class="toggle" @click="toggle('ownerMenu')"><span class="caret">{{ collapsed.ownerMenu ? '▸' : '▾' }}</span>菜单管理</h3>
    <div v-show="!collapsed.ownerMenu">
      <ul class="list" v-if="owner.menu.length">
        <li v-for="it in owner.menu" :key="it.id" class="row" :class="{ dim: !it.active }">
          <span>{{ it.seq }}. {{ it.name }} <em class="muted">{{ it.price }}/{{ it.unit }}</em></span>
          <span class="qtybox">
            <button class="btn tiny ghost" @click="editItem(it)">修改</button>
            <button class="btn tiny ghost" v-if="it.active" @click="toggleItem(it, false)">下架</button>
            <button class="btn tiny ghost" v-else @click="toggleItem(it, true)">上架</button>
          </span>
        </li>
      </ul>
      <p v-else class="muted">还没有菜品。</p>

      <div class="form inset">
        <b>新增菜品</b>
        <label>菜名<input v-model.trim="newItem.name" placeholder="如 红烧肉"></label>
        <div class="inline">
          <label>价格<input v-model.trim="newItem.price" placeholder="38.00"></label>
          <label>单位<input v-model.trim="newItem.unit" placeholder="份"></label>
        </div>
        <button class="btn" @click="addItem">添加</button>
      </div>
    </div>

    <h3>我的餐桌</h3>
    <ul class="list" v-if="activeOwnerTables.length">
      <li v-for="t in activeOwnerTables" :key="t.id" class="row link" @click="go('owner/tables/' + t.id)">
        <span>{{ t.name }} <em class="muted">{{ t.status_label }}</em></span>
        <span class="muted">{{ t.quantity }}/{{ t.min_quantity }} 份 · {{ t.amount }}</span>
      </li>
    </ul>
    <p v-if="!activeOwnerTables.length && !historyOwnerTables.length" class="muted">暂无餐桌。</p>
    <p v-else-if="!activeOwnerTables.length" class="muted">暂无进行中餐桌。</p>
    <template v-if="historyOwnerTables.length">
      <h3 class="toggle" @click="toggle('ownerHistory')"><span class="caret">{{ collapsed.ownerHistory ? '▸' : '▾' }}</span>历史餐桌（已结算/已取消）{{ historyOwnerTables.length }}</h3>
      <ul class="list" v-show="!collapsed.ownerHistory">
        <li v-for="t in historyOwnerTables" :key="t.id" class="row link" @click="go('owner/tables/' + t.id)">
          <span>{{ t.name }} <em class="muted">{{ t.status_label }}</em></span>
          <span class="muted">{{ t.quantity }}/{{ t.min_quantity }} 份 · {{ t.amount }}</span>
        </li>
      </ul>
    </template>
  </div>

  <!-- 店家：餐桌详情 -->
  <div v-else-if="route.view === 'ownerTable' && ownerTable" class="card wide">
    <p class="back"><a @click="go('owner')">← 店家后台</a></p>
    <h2>{{ ownerTable.table.name }}</h2>
    <p class="muted">{{ ownerTable.table.status_label }} · {{ ownerTable.summary.quantity }} 份 · 合计 {{ ownerTable.summary.grand_total }}</p>
    <h3>菜品汇总</h3>
    <ul class="list" v-if="ownerTable.summary.dishes.length">
      <li v-for="d in ownerTable.summary.dishes" :key="d.name" class="row">
        <span>{{ d.name }}</span><span class="muted">×{{ d.quantity }} {{ d.unit }} = {{ d.amount }}</span>
      </li>
    </ul>
    <p v-else class="muted">暂无人点餐。</p>
    <h3>按人</h3>
    <ul class="list" v-if="ownerTable.summary.persons.length">
      <li v-for="p in ownerTable.summary.persons" :key="p.user_id" class="row">
        <span>{{ p.display_name }}</span><span class="muted">{{ p.total }}</span>
      </li>
    </ul>
  </div>

  <!-- 通知中心 -->
  <div v-else-if="route.view === 'notifications'" class="card">
    <p class="back"><a @click="go('')">← 我的团</a></p>
    <h2>通知
      <button class="btn tiny ghost" v-if="unread > 0" @click="markAllRead">全部已读</button>
    </h2>
    <ul class="list" v-if="notif.items.length">
      <li v-for="n in notif.items" :key="n.id" class="row" :class="{ dim: n.read }">
        <span @click="openNotif(n)" style="cursor:pointer">
          <b v-if="!n.read" class="dot"></b>{{ n.text }}
        </span>
        <span class="muted">{{ n.created_at }}</span>
      </li>
    </ul>
    <p v-else class="muted">暂无通知。</p>
  </div>

  <!-- 团主后台 -->
  <div v-else-if="route.view === 'leader'" class="card wide">
    <p class="back"><a @click="go('')">← 我的团</a></p>
    <h2>团主后台</h2>

    <h3>加入申请</h3>
    <ul class="list" v-if="leader.joins.length">
      <li v-for="j in leader.joins" :key="j.id" class="row">
        <span>{{ j.user_name }} → {{ j.chat_title }}<em class="muted" v-if="j.message">（{{ j.message }}）</em></span>
        <span class="qtybox">
          <button class="btn tiny" @click="approveJoin(j.id)">同意</button>
          <button class="btn tiny ghost" @click="rejectJoin(j.id)">拒绝</button>
        </span>
      </li>
    </ul>
    <p v-else class="muted">暂无待处理申请。</p>

    <h3 class="toggle" @click="toggle('leadTables')"><span class="caret">{{ collapsed.leadTables ? '▸' : '▾' }}</span>我主持的餐桌</h3>
    <div v-show="!collapsed.leadTables">
      <ul class="list" v-if="activeLeaderTables.length">
        <li v-for="t in activeLeaderTables" :key="t.id" class="row link" @click="go('tables/' + t.id)">
          <span>{{ t.name }} <em class="muted">{{ t.status_label }}</em></span>
          <span class="muted">{{ t.quantity }}/{{ t.min_quantity }} 份 · 应收 {{ t.billed }}｜已收 {{ t.paid }}｜未收 {{ t.unpaid }}</span>
        </li>
      </ul>
      <p v-if="!activeLeaderTables.length && !historyLeaderTables.length" class="muted">还没有开过桌。</p>
      <p v-else-if="!activeLeaderTables.length" class="muted">暂无进行中餐桌。</p>
      <template v-if="historyLeaderTables.length">
        <h3 class="toggle" @click="toggle('leadHistory')"><span class="caret">{{ collapsed.leadHistory ? '▸' : '▾' }}</span>历史餐桌（已结算/已取消）{{ historyLeaderTables.length }}</h3>
        <ul class="list" v-show="!collapsed.leadHistory">
          <li v-for="t in historyLeaderTables" :key="t.id" class="row link" @click="go('tables/' + t.id)">
            <span>{{ t.name }} <em class="muted">{{ t.status_label }}</em></span>
            <span class="muted">{{ t.quantity }}/{{ t.min_quantity }} 份 · 应收 {{ t.billed }}｜已收 {{ t.paid }}｜未收 {{ t.unpaid }}</span>
          </li>
        </ul>
      </template>
    </div>

    <h3>待确认充值（合计 {{ leader.pending_total }}）</h3>
    <ul class="list" v-if="leader.pending.length">
      <li v-for="t in leader.pending" :key="t.id" class="row">
        <span>
          #{{ t.id }} {{ t.member_name }} · {{ t.method_label }} {{ t.amount }}
          <a v-if="t.proof_url" :href="t.proof_url" target="_blank">凭证</a>
          <template v-if="t.ocr_amount">
            <br><span :class="{ neg: t.ocr_mismatch }">OCR 金额：{{ t.ocr_amount }}<template v-if="t.ocr_mismatch"> ⚠️ 与申报金额不一致</template></span>
          </template>
          <template v-if="t.ocr_reference">
            <br><span class="muted">OCR 参考号：{{ t.ocr_reference }}</span>
          </template>
        </span>
        <span class="qtybox">
          <button class="btn tiny" @click="confirmTopup(t.id)">入账</button>
          <button class="btn tiny ghost" @click="rejectTopup(t.id)">退回</button>
        </span>
      </li>
    </ul>
    <p v-else class="muted">暂无待确认充值。</p>

    <h3 class="toggle" @click="toggle('leadBalances')"><span class="caret">{{ collapsed.leadBalances ? '▸' : '▾' }}</span>成员余额（合计 {{ leader.total_balance }}，欠费 {{ leader.overdrawn_count }} 人）</h3>
    <div v-show="!collapsed.leadBalances">
      <ul class="list" v-if="leader.members.length">
        <li v-for="m in leader.members" :key="m.member_user_id" class="row">
          <span>{{ m.member_name }}</span>
          <span class="qtybox">
            <span :class="{ neg: m.overdrawn }">{{ m.balance }}</span>
            <button class="btn tiny ghost" @click="sendRedPacket(m)">发红包</button>
          </span>
        </li>
      </ul>
      <p v-else class="muted">暂无成员余额。</p>
    </div>

    <h3 class="toggle" @click="toggle('leadBills')"><span class="caret">{{ collapsed.leadBills ? '▸' : '▾' }}</span>应收记录（未扣款合计 {{ leader.unpaid_total }}）</h3>
    <div v-show="!collapsed.leadBills">
      <ul class="list" v-if="leader.bills.length">
        <li v-for="b in leader.bills" :key="b.id" class="row">
          <span>{{ b.table_name }} · {{ b.display_name }}</span>
          <span class="muted">{{ b.amount }} · {{ b.status_label }}</span>
        </li>
      </ul>
      <p v-else class="muted">暂无账单。</p>
    </div>

    <h3 class="toggle" @click="toggle('leadTxs')"><span class="caret">{{ collapsed.leadTxs ? '▸' : '▾' }}</span>流水</h3>
    <div v-show="!collapsed.leadTxs">
      <ul class="list" v-if="leader.txs.length">
        <li v-for="t in leader.txs" :key="t.id" class="row">
          <span>{{ t.member_name }} {{ t.type_label }} {{ t.amount }}</span>
          <span class="muted">余额 {{ t.balance_after }} · {{ t.created_at }}</span>
        </li>
      </ul>
      <p v-else class="muted">暂无流水。</p>
    </div>

    <h3>收款方式</h3>
    <div v-for="a in leader.accounts" :key="a.method" class="form inset">
      <b>{{ a.label }}</b>
      <label>账号 / 说明<input v-model.trim="acctForm[a.method].account" placeholder="Gcash 号码或现金说明"></label>
      <label>户名<input v-model.trim="acctForm[a.method].account_name"></label>
      <label>备注<input v-model.trim="acctForm[a.method].note"></label>
      <label v-if="a.method === 'gcash'">收款码（PNG/JPG）<input type="file" :ref="el => setAcctFile(a.method, el)" accept="image/png,image/jpeg"></label>
      <div v-if="a.qr_url"><img :src="a.qr_url" class="qr"></div>
      <div class="inline">
        <button class="btn tiny" @click="saveAcct(a.method)">保存</button>
        <button class="btn tiny ghost" v-if="a.configured" @click="deleteAcct(a.method)">删除</button>
      </div>
    </div>
  </div>
</div>
`;

createApp({
  template: TEMPLATE,
  setup() {
    const loading = ref(true);
    const me = ref(null);
    const error = ref('');
    const notice = ref('');
    const toast = ref('');
    const toastErr = ref(false);
    const submitting = reactive({});
    let toastTimer = null;
    function showToast(msg, isErr) {
      toast.value = msg;
      toastErr.value = !!isErr;
      if (toastTimer) clearTimeout(toastTimer);
      toastTimer = setTimeout(() => { toast.value = ''; }, 3000);
    }
    const meta = ref(null);
    const widgetEl = ref(null);
    const proofInput = ref(null);
    const groups = ref([]);
    const group = ref(null);
    const members = ref([]);
    const groupTables = ref([]);
    const restaurants = ref([]);
    const detail = ref(null);
    const advance = reactive({
      chatId: 0, weekStart: '', weekEnd: '', weekLabel: '',
      currentWeek: '', nextWeek: '', allowNext: false, editable: false,
      balance: '0.00', days: [], restaurants: [], plans: [], menu: [], authorization: null,
    });
    const advForm = reactive({ restaurant_id: 0, authorize: false, qty: {} });
    const advTotal = computed(() => {
      let cents = 0;
      (advance.menu || []).forEach((m) => {
        const price = Math.round(parseFloat(m.price || '0') * 100);
        (advance.days || []).forEach((d) => {
          if (!d.selectable || advDayLocked(d.serve_date)) return;
          const q = Number(advForm.qty[d.serve_date + ':' + m.id] || 0);
          if (q > 0) cents += price * q;
        });
      });
      return (cents / 100).toFixed(2);
    });
    const advInsufficient = computed(() => {
      const bal = Math.round(parseFloat(advance.balance || '0') * 100);
      const need = Math.round(parseFloat(advTotal.value || '0') * 100);
      return need > bal;
    });
    const advRestaurantName = computed(() => {
      const r = (advance.restaurants || []).find((x) => x.id === advForm.restaurant_id);
      return r ? r.name : '';
    });
    const route = reactive({ view: '', id: 0 });
    const telegramGroups = ref([]);
    const renameName = ref('');
    const newGroupForm = reactive({ name: '', table_name: '', telegram_chat_id: 0, restaurant_id: 0, min_quantity: 1, deadline: '', serve_date: '', meal_type: 'lunch', delivery_address: '', delivery_time: '', contact_name: '', contact_phone: '', contact_time: '' });
    const openForm = reactive({ restaurant_id: 0, name: '', min_quantity: 1, deadline: '', serve_date: '', meal_type: 'lunch', delivery_address: '', delivery_time: '', contact_name: '', contact_phone: '', contact_time: '' });
    const qty = reactive({});
    const notes = reactive({});
    const dailyOrder = reactive({ menu_item_id: 0, qty: 1, meat: [], veg: [] });
    const reorder = reactive({ item_id: 0, qty: 1 });

    const wallets = ref([]);
    const bills = ref([]);
    const txs = ref([]);
    const topups = ref([]);
    const accounts = ref([]);
    const leaderOptions = ref([]);
    const topupForm = reactive({ leader_user_id: 0, method: 'gcash', amount: '', note: '' });
    const apiToken = reactive({ configured: false, token: '', created_at: '', updated_at: '', last_used_at: '' });

    const isLeader = computed(() => !!(me.value && me.value.roles && me.value.roles.includes('leader')));
    const reopenable = computed(() => detail.value &&
      ['failed', 'succeeded', 'order_sent', 'supplement'].includes(detail.value.table.status));
    const groupDeletable = computed(() => groupTables.value.length > 0 &&
      groupTables.value.every((t) => t.status === 'cancelled'));
    const canResend = computed(() => detail.value &&
      ['order_sent', 'supplement', 'serving', 'settled'].includes(detail.value.table.status));
    // 已欠费（余额为负）不允许参与团餐
    const overLimit = computed(() => {
      const b = me.value && parseFloat(me.value.balance);
      return !isNaN(b) && b < 0;
    });
    const dailySets = computed(() => {
      const menu = (detail.value && detail.value.menu) || [];
      return menu.filter((m) => /两荤一素|两荤两素|三荤一素/.test(m.name));
    });
    const selectedDailySet = computed(() =>
      dailySets.value.find((m) => m.id === dailyOrder.menu_item_id) || null);
    const dailyReq = computed(() => {
      const name = selectedDailySet.value ? selectedDailySet.value.name : '';
      if (name.includes('两荤一素')) return { meat: 2, veg: 1 };
      if (name.includes('两荤两素')) return { meat: 2, veg: 2 };
      if (name.includes('三荤一素')) return { meat: 3, veg: 1 };
      return { meat: 0, veg: 0 };
    });
    const dailyMeatOptions = computed(() => {
      const opts = (detail.value && detail.value.daily_menu && detail.value.daily_menu.options) || [];
      return opts.filter((o) => o.kind === 'meat');
    });
    const dailyVegOptions = computed(() => {
      const opts = (detail.value && detail.value.daily_menu && detail.value.daily_menu.options) || [];
      return opts.filter((o) => o.kind === 'veg');
    });
    const dailyReady = computed(() => !!selectedDailySet.value && dailyOrder.qty > 0 &&
      dailyOrder.meat.length === dailyReq.value.meat &&
      dailyOrder.veg.length === dailyReq.value.veg);
    const isHistoryTable = (t) => t.status === 'settled' || t.status === 'cancelled';
    const activeGroupTables = computed(() => groupTables.value.filter((t) => !isHistoryTable(t)));
    const historyGroupTables = computed(() => groupTables.value.filter(isHistoryTable));
    const activeOwnerTables = computed(() => owner.tables.filter((t) => !isHistoryTable(t)));
    const historyOwnerTables = computed(() => owner.tables.filter(isHistoryTable));
    const activeLeaderTables = computed(() => leader.tables.filter((t) => !isHistoryTable(t)));
    const historyLeaderTables = computed(() => leader.tables.filter(isHistoryTable));
    const tableAction = reactive({ deadline: '', min_quantity: 0 });
    const deliveryForm = reactive({ delivery_address: '', delivery_time: '', contact_name: '', contact_phone: '', contact_time: '' });
    const leader = reactive({
      pending: [], history: [], members: [], bills: [], txs: [], accounts: [], tables: [], joins: [],
      pending_total: '0', unpaid_total: '0', total_balance: '0',
      member_count: 0, overdrawn_count: 0,
    });
    const acctForm = reactive({
      gcash: { account: '', account_name: '', note: '' },
      cash: { account: '', account_name: '', note: '' },
    });
    const acctFiles = {};

    // restaurants（已认领餐馆）在开桌表单处已声明，这里复用同一个 ref
    const restaurant = ref(null);
    const owner = reactive({ info: null, list: [], selrid: 0, menu: [], tables: [], activeCount: 0 });
    const ownerContact = reactive({ order_contact: '' });
    const ownerTable = ref(null);
    const newItem = reactive({ name: '', price: '', unit: '' });
    const isOwner = computed(() => !!(me.value && me.value.is_owner));

    // 可折叠区块：默认收起，点击标题展开
    const collapsed = reactive({ topups: true, bills: true, txs: true, menu: true, leadTables: true, leadBills: true, leadBalances: true, leadTxs: true, ownerMenu: true, groupHistory: true, ownerHistory: true, leadHistory: true });
    function toggle(key) { collapsed[key] = !collapsed[key]; }

    const unread = ref(0);
    const notif = reactive({ items: [] });
    let es = null;

    async function refreshNotifications() {
      try {
        const d = await api('/api/notifications');
        unread.value = d.unread;
        notif.items = d.items || [];
      } catch (e) { /* 静默 */ }
    }

    function openNotif(n) {
      if (!n.read) { markRead(n.id); }
      if (n.table_id) go('tables/' + n.table_id);
    }

    async function markRead(id) {
      try {
        await api('/api/notifications/' + id + '/read', { method: 'POST' });
        const n = notif.items.find((x) => x.id === id);
        if (n) n.read = true;
        unread.value = Math.max(0, unread.value - 1);
      } catch (e) { /* 静默 */ }
    }

    async function markAllRead() {
      try {
        await api('/api/notifications/read-all', { method: 'POST' });
        notif.items.forEach((n) => { n.read = true; });
        unread.value = 0;
      } catch (e) { error.value = e.message; }
    }

    function startTableStream(id) {
      stopTableStream();
      if (!window.EventSource) return;
      es = new EventSource('/api/tables/' + id + '/events');
      es.addEventListener('update', async () => {
        try {
          const d = await api('/api/tables/' + id);
          if (detail.value && detail.value.table.id === id) detail.value = d;
        } catch (e) { /* 静默 */ }
      });
    }

    function stopTableStream() {
      if (es) { es.close(); es = null; }
    }

    function csrf() { return (me.value && me.value.csrf) || ''; }

    async function api(path, opts) {
      opts = opts || {};
      const headers = opts.headers || {};
      if (opts.method && opts.method !== 'GET') headers['X-CSRF-Token'] = csrf();
      if (opts.body && typeof opts.body !== 'string' && !(opts.body instanceof FormData)) {
        headers['Content-Type'] = 'application/json';
        opts.body = JSON.stringify(opts.body);
      }
      opts.headers = headers;
      const res = await fetch(path, opts);
      const data = await res.json().catch(() => ({}));
      if (res.status === 401 && me.value) {
        // 会话失效：切回未登录界面（显示「登入」）
        me.value = null;
        detail.value = null;
        group.value = null;
      }
      if (!res.ok) throw new Error(data.error || ('HTTP ' + res.status));
      return data;
    }

    function go(path) { window.location.hash = '#/' + (path || ''); }

    function fmtTime(s) {
      if (!s) return '';
      const d = new Date(s);
      const p = (n) => String(n).padStart(2, '0');
      return d.getFullYear() + '-' + p(d.getMonth() + 1) + '-' + p(d.getDate()) + ' ' + p(d.getHours()) + ':' + p(d.getMinutes());
    }

    async function loadMeta() { meta.value = await api('/api/meta'); }

    function renderWidget() {
      if (!meta.value || !meta.value.bot_username || !widgetEl.value) return;
      // 用 onauth 回调而非 data-auth-url：后者会顶层跳转到 API，浏览器
      // 会把返回的 JSON 直接显示出来，SPA 也就"进不去"了。
      window.onTelegramAuth = async (user) => {
        error.value = '';
        try {
          await api('/api/auth/telegram', { method: 'POST', body: user });
          await boot();
          if (me.value) { notice.value = '登录成功'; refreshNotifications(); }
        } catch (e) { error.value = e.message; }
      };
      const s = document.createElement('script');
      s.async = true;
      s.src = 'https://telegram.org/js/telegram-widget.js?22';
      s.setAttribute('data-telegram-login', meta.value.bot_username);
      s.setAttribute('data-size', 'large');
      s.setAttribute('data-onauth', 'onTelegramAuth(user)');
      s.setAttribute('data-request-access', 'write');
      widgetEl.value.innerHTML = '';
      widgetEl.value.appendChild(s);
    }

    async function fetchMe() {
      const res = await fetch('/api/me');
      if (res.status === 401) return null;
      if (!res.ok) throw new Error('HTTP ' + res.status);
      return res.json();
    }

    async function devLogin() {
      error.value = '';
      try { await api('/api/auth/dev', { method: 'POST' }); await boot(); }
      catch (e) { error.value = e.message; }
    }

    // 未登录时的「登入」：用 Telegram 登录组件弹窗；未就绪则引导到页面里的登录按钮
    function login() {
      error.value = '';
      const bid = meta.value && meta.value.bot_id;
      if (bid && window.Telegram && window.Telegram.Login && window.Telegram.Login.auth) {
        window.Telegram.Login.auth({ bot_id: Number(bid), request_access: 'write' }, (user) => {
          if (user) window.onTelegramAuth(user);
        });
        return;
      }
      if (widgetEl.value) {
        widgetEl.value.scrollIntoView({ behavior: 'smooth', block: 'center' });
      } else {
        renderWidget();
      }
      showToast('请点击下方 Telegram 登录按钮', false);
    }

    async function logout() {
      try { await api('/api/auth/logout', { method: 'POST' }); } catch (e) { /* ignore */ }
      me.value = null; detail.value = null; group.value = null; groups.value = [];
      await boot();
      renderWidget();
    }

    async function loadGroups() { groups.value = (await api('/api/groups')).groups || []; }

    async function loadGroup(id) {
      const d = await api('/api/groups/' + id);
      group.value = d.group;
      members.value = d.members || [];
      groupTables.value = d.tables || [];
      renameName.value = '';
      if (d.group.is_leader) {
        restaurants.value = (await api('/api/restaurants')).restaurants || [];
        if (!openForm.deadline) openForm.deadline = defaultDeadline();
        if (!openForm.serve_date) openForm.serve_date = defaultServeDate();
        if (!openForm.name) openForm.name = defaultTableName();
        await prefillDelivery(openForm);
      }
    }

    async function loadTelegramGroups() {
      telegramGroups.value = (await api('/api/telegram-groups')).groups || [];
    }

    function advDayPlan(date) {
      const plan = advance.plans.find((p) => p.restaurant_id === advForm.restaurant_id);
      return plan ? plan.days.find((d) => d.serve_date === date) : null;
    }

    function advDayLocked(date) {
      const d = advDayPlan(date);
      return !!(d && (d.status === 'applied' || d.status === 'expired'));
    }

    function applyAdvanceResponse(d) {
      advance.weekStart = d.week_start || '';
      advance.weekEnd = d.week_end || '';
      advance.weekLabel = d.week_label || '';
      advance.currentWeek = d.current_week || '';
      advance.nextWeek = d.next_week || '';
      advance.allowNext = !!d.allow_next;
      advance.editable = !!d.editable;
      advance.balance = d.balance || '0.00';
      advance.days = d.days || [];
      advance.restaurants = d.restaurants || [];
      advance.plans = d.plans || [];
      advance.menu = d.menu || [];
      advance.authorization = d.authorization || null;

      if (advForm.restaurant_id && !advance.restaurants.some((r) => r.id === advForm.restaurant_id)) {
        advForm.restaurant_id = 0;
      }
      const qty = {};
      (advance.menu || []).forEach((m) => {
        (advance.days || []).forEach((day) => {
          qty[day.serve_date + ':' + m.id] = 0;
        });
      });
      const plan = advance.plans.find((p) => p.restaurant_id === advForm.restaurant_id);
      if (plan) {
        plan.days.forEach((pd) => {
          pd.items.forEach((it) => {
            qty[pd.serve_date + ':' + it.menu_item_id] = it.quantity;
          });
        });
      }
      advForm.qty = qty;
      advForm.authorize = !!(advance.authorization && advance.authorization.status === 'active');
    }

    async function loadAdvance(chatId, weekStart) {
      advance.chatId = chatId;
      const q = new URLSearchParams({ chat_id: String(chatId) });
      if (weekStart) q.set('week_start', weekStart);
      if (advForm.restaurant_id) q.set('restaurant_id', String(advForm.restaurant_id));
      const d = await api('/api/advance?' + q.toString());
      applyAdvanceResponse(d);
      if (!advForm.restaurant_id && advance.restaurants.length) {
        advForm.restaurant_id = advance.restaurants[0].id;
        await loadAdvance(chatId, d.week_start);
      }
    }

    async function switchAdvanceWeek(weekStart) {
      if (!weekStart) return;
      try { await loadAdvance(advance.chatId, weekStart); }
      catch (e) { error.value = e.message; }
    }

    async function loadAdvanceRestaurant() {
      try { await loadAdvance(advance.chatId, advance.weekStart); }
      catch (e) { error.value = e.message; }
    }

    async function saveAdvance() {
      if (!advForm.restaurant_id) { error.value = '请选择餐厅'; return; }
      if (!advForm.authorize) { error.value = '请先勾选授权团主自动下单'; return; }
      const days = [];
      (advance.days || []).forEach((day) => {
        if (!day.selectable) return;
        const prev = advDayPlan(day.serve_date);
        if (prev && (prev.status === 'applied' || prev.status === 'expired')) return;
        const items = [];
        (advance.menu || []).forEach((m) => {
          const q = Number(advForm.qty[day.serve_date + ':' + m.id] || 0);
          if (q > 0) items.push({ menu_item_id: m.id, qty: q });
        });
        days.push({ serve_date: day.serve_date, items });
      });
      error.value = '';
      try {
        const r = await api('/api/advance', { method: 'PUT', body: {
          chat_id: advance.chatId, restaurant_id: advForm.restaurant_id,
          week_start: advance.weekStart, authorize: true, days,
        }});
        notice.value = r.applied_now > 0
          ? '已保存，并自动落单 ' + r.applied_now + ' 天'
          : '已保存提前点餐';
        showToast('✅ ' + notice.value, false);
        await loadAdvance(advance.chatId, advance.weekStart);
      } catch (e) { error.value = e.message; showToast('❌ ' + e.message, true); }
    }

    async function cancelAdvancePlan(id) {
      if (!window.confirm('取消该计划？已自动下单的天不受影响。')) return;
      try {
        await api('/api/advance/' + id, { method: 'DELETE' });
        notice.value = '已取消计划';
        await loadAdvance(advance.chatId, advance.weekStart);
      } catch (e) { error.value = e.message; }
    }

    async function retryAdvanceDay(id) {
      try {
        await api('/api/advance/days/' + id + '/retry', { method: 'POST' });
        notice.value = '重试成功，已自动下单';
        showToast('✅ 已自动下单', false);
        await loadAdvance(advance.chatId, advance.weekStart);
      } catch (e) { error.value = e.message; showToast('❌ ' + e.message, true); }
    }

    async function revokeAdvanceAuth() {
      if (!advance.authorization) return;
      if (!window.confirm('撤销后未落单的提前点餐会取消，确认撤销？')) return;
      try {
        const r = await api('/api/advance/authorizations/' + advance.authorization.id, { method: 'DELETE' });
        notice.value = '已撤销授权' + (r.cancelled_days ? '，取消 ' + r.cancelled_days + ' 天' : '');
        await loadAdvance(advance.chatId, advance.weekStart);
      } catch (e) { error.value = e.message; }
    }

    // 用团主的默认送餐信息（bot /mytemplate 设置）预填开桌表单，避免发单时地址为空
    async function prefillDelivery(form) {
      try {
        const t = await api('/api/leader/template');
        if (!form.delivery_address) form.delivery_address = t.delivery_address || '';
        if (!form.delivery_time) form.delivery_time = t.delivery_time || '';
        if (!form.contact_name) form.contact_name = t.contact_name || '';
        if (!form.contact_phone) form.contact_phone = t.contact_phone || '';
        if (!form.contact_time) form.contact_time = t.contact_time || '';
      } catch (e) { /* 未设置模板时忽略 */ }
    }

    async function loadTable(id) {
      detail.value = await api('/api/tables/' + id);
      detail.value.menu.forEach((m) => { if (!qty[m.id]) qty[m.id] = 1; });
      if (detail.value.daily_menu) {
        detail.value.menu.forEach((m) => { if (!notes[m.id]) notes[m.id] = ''; });
        (detail.value.my_items || []).forEach((it) => {
          if (it.note) notes[it.menu_item_id] = it.note;
        });
        initDailyOrder();
      }
      tableAction.deadline = defaultDeadline();
      tableAction.min_quantity = 0;
      const tt = detail.value.table;
      deliveryForm.delivery_address = tt.delivery_address || '';
      deliveryForm.delivery_time = tt.delivery_time || '';
      deliveryForm.contact_name = tt.contact_name || '';
      deliveryForm.contact_phone = tt.contact_phone || '';
      deliveryForm.contact_time = tt.contact_time || '';
      // 旧桌没送餐信息时，用团主默认模板预填，点「保存」即可修复
      if (detail.value.can && detail.value.can.manage && !tt.delivery_address && !tt.delivery_time && !tt.contact_name) {
        await prefillDelivery(deliveryForm);
      }
      startTableStream(id);
    }

    async function loadRestaurants() {
      restaurants.value = (await api('/api/restaurants')).restaurants || [];
    }

    async function loadRestaurant(id) {
      restaurant.value = await api('/api/restaurants/' + id);
    }

    async function loadOwner() {
      const res = await api('/api/owner/restaurants');
      owner.list = res.restaurants || [];
      if (!owner.list.length) { owner.info = null; owner.menu = []; owner.tables = []; return; }
      if (!owner.list.some((r) => r.id === owner.selrid)) owner.selrid = owner.list[0].id;
      owner.info = owner.list.find((r) => r.id === owner.selrid);
      ownerContact.order_contact = owner.info.order_contact || '';
      owner.menu = (await api('/api/owner/menu?restaurant_id=' + owner.selrid)).items || [];
      owner.activeCount = owner.menu.filter((i) => i.active).length;
      owner.tables = (await api('/api/owner/tables?restaurant_id=' + owner.selrid)).tables || [];
    }

    async function selectRestaurant(id) {
      owner.selrid = Number(id);
      await loadOwner();
    }

    async function saveOwnerContact() {
      try {
        const r = await api('/api/owner/contact', { method: 'POST', body: {
          restaurant_id: owner.selrid,
          order_contact: ownerContact.order_contact,
        }});
        ownerContact.order_contact = r.order_contact || '';
        notice.value = r.order_contact ? '下单联络人已保存' : '下单联络人已清除';
        showToast('✅ 已保存', false);
        await loadOwner();
      } catch (e) { error.value = e.message; showToast('❌ ' + e.message, true); }
    }

    async function loadOwnerTable(id) {
      ownerTable.value = await api('/api/owner/tables/' + id);
    }

    async function addItem() {
      if (!newItem.name || !newItem.price) { error.value = '请填写菜名和价格'; return; }
      try {
        await api('/api/owner/menu?restaurant_id=' + owner.selrid, { method: 'POST', body: { name: newItem.name, price: newItem.price, unit: newItem.unit } });
        newItem.name = ''; newItem.price = ''; newItem.unit = '';
        await loadOwner();
      } catch (e) { error.value = e.message; }
    }

    async function editItem(it) {
      const name = window.prompt('菜名', it.name); if (name === null) return;
      const price = window.prompt('价格', it.price); if (price === null) return;
      const unit = window.prompt('单位', it.unit); if (unit === null) return;
      try {
        await api('/api/owner/menu/' + it.id, { method: 'POST', body: { name, price, unit } });
        await loadOwner();
      } catch (e) { error.value = e.message; }
    }

    async function toggleItem(it, active) {
      try {
        if (active) await api('/api/owner/menu/' + it.id + '/restore', { method: 'POST' });
        else await api('/api/owner/menu/' + it.id, { method: 'DELETE' });
        await loadOwner();
      } catch (e) { error.value = e.message; }
    }

    async function joinTable() {
      try {
        await api('/api/tables/' + detail.value.table.id + '/join', { method: 'POST', body: {} });
        notice.value = '已提交加入申请，等待团主同意';
        await loadTable(detail.value.table.id);
      } catch (e) { error.value = e.message; }
    }

    async function approveJoin(id) {
      try {
        await api('/api/leader/join-requests/' + id + '/approve', { method: 'POST' });
        notice.value = '已同意加入';
        await loadLeader();
      } catch (e) { error.value = e.message; }
    }

    async function rejectJoin(id) {
      try {
        await api('/api/leader/join-requests/' + id + '/reject', { method: 'POST' });
        notice.value = '已拒绝';
        await loadLeader();
      } catch (e) { error.value = e.message; }
    }

    async function loadLeader() {
      const [tp, bills, members, txs, accts, tbls, joins] = await Promise.all([
        api('/api/leader/topups'), api('/api/leader/bills'), api('/api/leader/members'),
        api('/api/leader/transactions'), api('/api/leader/accounts'), api('/api/leader/tables'),
        api('/api/leader/join-requests'),
      ]);
      leader.tables = tbls.tables || [];
      leader.joins = joins.requests || [];
      leader.pending = tp.pending || [];
      leader.history = tp.history || [];
      leader.pending_total = tp.pending_total;
      leader.bills = bills.bills || [];
      leader.unpaid_total = bills.unpaid_total;
      leader.members = members.members || [];
      leader.total_balance = members.total_balance;
      leader.member_count = members.member_count;
      leader.overdrawn_count = members.overdrawn_count;
      leader.txs = txs.transactions || [];
      leader.accounts = accts.accounts || [];
      leader.accounts.forEach((a) => {
        acctForm[a.method].account = a.account || '';
        acctForm[a.method].account_name = a.account_name || '';
        acctForm[a.method].note = a.note || '';
      });
    }

    async function sendRedPacket(m) {
      const amount = window.prompt('发给「' + m.member_name + '」的红包金额', '');
      if (amount === null) return;
      const n = parseFloat(amount);
      if (isNaN(n) || n <= 0) { error.value = '请输入正确的红包金额'; return; }
      const note = window.prompt('备注（可选，如：部分退款）', '部分退款');
      if (note === null) return;
      try {
        const r = await api('/api/leader/red-packet', { method: 'POST', body: {
          member_user_id: m.member_user_id,
          amount: n.toFixed(2),
          note: note,
        }});
        notice.value = '已给 ' + r.member_name + ' 发红包 ' + r.amount + '，余额 ' + r.new_balance;
        showToast('🧧 红包已发放', false);
        await loadLeader();
      } catch (e) { error.value = e.message; showToast('❌ ' + e.message, true); }
    }

    function setAcctFile(method, el) { if (el && el.files) acctFiles[method] = el; }

    async function confirmTopup(id) {
      try { await api('/api/leader/topups/' + id + '/confirm', { method: 'POST' }); notice.value = '已入账 #' + id; await loadLeader(); }
      catch (e) { error.value = e.message; }
    }

    async function rejectTopup(id) {
      const reason = window.prompt('退回原因', '金额与凭证不符');
      if (reason === null) return;
      try { await api('/api/leader/topups/' + id + '/reject', { method: 'POST', body: { reason } }); notice.value = '已退回 #' + id; await loadLeader(); }
      catch (e) { error.value = e.message; }
    }

    async function saveAcct(method) {
      const fd = new FormData();
      fd.append('method', method);
      fd.append('account', acctForm[method].account || '');
      fd.append('account_name', acctForm[method].account_name || '');
      fd.append('note', acctForm[method].note || '');
      const el = acctFiles[method];
      const f = el && el.files && el.files[0];
      if (f) fd.append('qr', f);
      try { await api('/api/leader/accounts', { method: 'POST', body: fd, headers: {} }); notice.value = '已保存收款方式'; await loadLeader(); }
      catch (e) { error.value = e.message; }
    }

    async function deleteAcct(method) {
      if (!window.confirm('确认删除该收款方式？')) return;
      try { await api('/api/leader/accounts/' + method, { method: 'DELETE' }); await loadLeader(); }
      catch (e) { error.value = e.message; }
    }

    async function extendTable() {
      try {
        await api('/api/tables/' + detail.value.table.id + '/extend', { method: 'POST', body: { deadline: tableAction.deadline } });
        notice.value = '已延期'; await loadTable(detail.value.table.id);
      } catch (e) { error.value = e.message; }
    }

    async function saveDelivery() {
      try {
        await api('/api/tables/' + detail.value.table.id + '/delivery', {
          method: 'POST', body: {
            delivery_address: deliveryForm.delivery_address,
            delivery_time: deliveryForm.delivery_time,
            contact_name: deliveryForm.contact_name,
            contact_phone: deliveryForm.contact_phone,
            contact_time: deliveryForm.contact_time,
          },
        });
        notice.value = '送餐信息已保存';
        showToast('✅ 送餐信息已保存', false);
        await loadTable(detail.value.table.id);
      } catch (e) { error.value = e.message; showToast('❌ ' + e.message, true); }
    }

    async function reopenTable() {
      try {
        await api('/api/tables/' + detail.value.table.id + '/reopen', { method: 'POST', body: { deadline: tableAction.deadline, min_quantity: tableAction.min_quantity || 0 } });
        notice.value = '已重开'; await loadTable(detail.value.table.id);
      } catch (e) { error.value = e.message; }
    }

    async function resendOrder() {
      if (!window.confirm('把当前点单 + 最新送餐信息重新发给店主？\n（用于修正发单后才填的送餐地址）')) return;
      try {
        const r = await api('/api/tables/' + detail.value.table.id + '/resend', { method: 'POST' });
        notice.value = r.dispatched ? '已重新发送给店主' : '已生成订单文本，但店主未与 bot 私聊，需手动转发';
        showToast(r.dispatched ? '✅ 已重发给店主' : '⚠️ 未能自动送达，请手动转发', !r.dispatched);
        await loadTable(detail.value.table.id);
      } catch (e) { error.value = e.message; showToast('❌ ' + e.message, true); }
    }

    async function settleTable() {
      if (!window.confirm('确认已代付并结算扣款？')) return;
      try {
        const r = await api('/api/tables/' + detail.value.table.id + '/settle', { method: 'POST' });
        notice.value = '已结算 ' + (r.bills ? r.bills.length : 0) + ' 人';
        await loadTable(detail.value.table.id);
      } catch (e) { error.value = e.message; }
    }

    async function refundTable() {
      if (!window.confirm('确认退款全部已扣款账单？')) return;
      try {
        const r = await api('/api/tables/' + detail.value.table.id + '/refund', { method: 'POST' });
        notice.value = '已退款 ' + (r.refunds ? r.refunds.length : 0) + ' 人';
        await loadTable(detail.value.table.id);
      } catch (e) { error.value = e.message; }
    }

    async function loadAccount() {
      const d = await api('/api/me/api-token');
      apiToken.configured = !!d.configured;
      apiToken.token = d.token || '';
      apiToken.created_at = d.created_at || '';
      apiToken.updated_at = d.updated_at || '';
      apiToken.last_used_at = d.last_used_at || '';
    }

    async function generateAPIToken() {
      if (apiToken.configured && !window.confirm('重新生成后旧 Token 立即失效，确认？')) return;
      try {
        const d = await api('/api/me/api-token', { method: 'POST' });
        apiToken.configured = true;
        apiToken.token = d.token;
        apiToken.created_at = d.created_at;
        apiToken.updated_at = d.updated_at;
        apiToken.last_used_at = '';
        notice.value = 'API Token 已生成';
        showToast('✅ API Token 已生成', false);
      } catch (e) { error.value = e.message; }
    }

    async function deleteAPIToken() {
      if (!window.confirm('删除后使用该 Token 的外部调用会立即失败，确认？')) return;
      try {
        await api('/api/me/api-token', { method: 'DELETE' });
        apiToken.configured = false;
        apiToken.token = '';
        apiToken.created_at = '';
        apiToken.updated_at = '';
        apiToken.last_used_at = '';
        notice.value = 'API Token 已删除';
      } catch (e) { error.value = e.message; }
    }

    async function loadWallet() {
      wallets.value = (await api('/api/me/wallets')).wallets || [];
      bills.value = (await api('/api/me/bills')).bills || [];
      txs.value = (await api('/api/me/transactions')).transactions || [];
      topups.value = (await api('/api/topups')).topups || [];

      // 团主选项：来自我的团（去重）+ 已有钱包
      const map = new Map();
      const gl = await api('/api/groups');
      (gl.groups || []).forEach((g) => {
        if (!map.has(g.leader_user_id)) map.set(g.leader_user_id, g.name + '（团主）');
      });
      wallets.value.forEach((w) => {
        if (!map.has(w.leader_user_id)) map.set(w.leader_user_id, w.leader_name);
      });
      leaderOptions.value = Array.from(map.entries()).map(([leader_id, label]) => ({ leader_id, label }));
    }

    async function loadAccounts() {
      accounts.value = [];
      if (!topupForm.leader_user_id) return;
      const d = await api('/api/leaders/' + topupForm.leader_user_id + '/accounts');
      accounts.value = d.accounts || [];
    }

    async function submitTopup() {
      if (!topupForm.leader_user_id) { error.value = '请选择团主'; return; }
      if (!topupForm.amount) { error.value = '请填写金额'; return; }
      const fd = new FormData();
      fd.append('leader_user_id', topupForm.leader_user_id);
      fd.append('method', topupForm.method);
      fd.append('amount', topupForm.amount);
      fd.append('note', topupForm.note || '');
      const f = proofInput.value && proofInput.value.files && proofInput.value.files[0];
      if (f) fd.append('proof', f);
      try {
        const r = await api('/api/topups', { method: 'POST', body: fd, headers: {} });
        notice.value = '充值已提交 #' + r.topup_id + '，等待团主确认';
        topupForm.amount = ''; topupForm.note = '';
        if (proofInput.value) proofInput.value.value = '';
        await loadWallet();
      } catch (e) { error.value = e.message; }
    }

    function defaultDeadline() {
      const d = new Date(Date.now() + 2 * 3600 * 1000);
      const p = (n) => String(n).padStart(2, '0');
      return d.getFullYear() + '-' + p(d.getMonth() + 1) + '-' + p(d.getDate()) + 'T' + p(d.getHours()) + ':' + p(d.getMinutes());
    }

    // 桌名默认「次日午餐」，与后端 domain.DefaultTableName 一致。
    function defaultTableName() {
      const d = new Date(Date.now() + 24 * 3600 * 1000);
      const p = (n) => String(n).padStart(2, '0');
      return d.getFullYear() + '-' + p(d.getMonth() + 1) + '-' + p(d.getDate()) + '午餐';
    }

    // 用餐日期默认次日，与桌名默认值保持一致。
    function defaultServeDate() {
      const d = new Date(Date.now() + 24 * 3600 * 1000);
      const p = (n) => String(n).padStart(2, '0');
      return d.getFullYear() + '-' + p(d.getMonth() + 1) + '-' + p(d.getDate());
    }

    async function routeChanged() {
      const hash = window.location.hash.replace(/^#\/?/, '');
      const parts = hash.split('/').filter(Boolean);
      error.value = '';
      if (!me.value) return;
      if (route.view === 'table') stopTableStream();
      try {
        if (parts[0] === 'groups' && parts[1]) { route.view = 'group'; route.id = +parts[1]; await loadGroup(route.id); }
        else if (parts[0] === 'tables' && parts[1]) { route.view = 'table'; route.id = +parts[1]; await loadTable(route.id); }
        else if (parts[0] === 'advance' && parts[1]) { route.view = 'advance'; route.id = +parts[1]; advForm.restaurant_id = 0; await loadAdvance(route.id); }
        else if (parts[0] === 'account') { route.view = 'account'; await loadAccount(); }
        else if (parts[0] === 'wallet') { route.view = 'wallet'; await loadWallet(); }
        else if (parts[0] === 'leader') { route.view = 'leader'; await loadLeader(); }
        else if (parts[0] === 'notifications') { route.view = 'notifications'; await refreshNotifications(); }
        else if (parts[0] === 'restaurants' && parts[1]) { route.view = 'restaurant'; route.id = +parts[1]; await loadRestaurant(route.id); }
        else if (parts[0] === 'restaurants') { route.view = 'restaurants'; await loadRestaurants(); }
        else if (parts[0] === 'owner' && parts[1] === 'tables' && parts[2]) { route.view = 'ownerTable'; route.id = +parts[2]; await loadOwnerTable(route.id); }
        else if (parts[0] === 'owner') { route.view = 'owner'; await loadOwner(); }
        else {
          route.view = 'home';
          await Promise.all([loadGroups(), loadRestaurants(), loadTelegramGroups()]);
          if (!newGroupForm.deadline) newGroupForm.deadline = defaultDeadline();
          if (!newGroupForm.serve_date) newGroupForm.serve_date = defaultServeDate();
          if (!newGroupForm.table_name) newGroupForm.table_name = defaultTableName();
          await prefillDelivery(newGroupForm);
        }
      } catch (e) { error.value = e.message; }
    }

    async function createGroup() {
      const f = newGroupForm;
      if (!f.name) { error.value = '请填写团名'; return; }
      if (!f.restaurant_id) { error.value = '请选择餐馆'; return; }
      if (!f.deadline) { error.value = '请选择截止时间'; return; }
      error.value = '';
      notice.value = '';
      try {
        const d = await api('/api/groups', { method: 'POST', body: {
          name: f.name, table_name: f.table_name, telegram_chat_id: f.telegram_chat_id || 0,
          restaurant_id: f.restaurant_id, min_quantity: f.min_quantity || 1,
          deadline: f.deadline, serve_date: f.serve_date, meal_type: f.meal_type,

          delivery_address: f.delivery_address, delivery_time: f.delivery_time,
          contact_name: f.contact_name, contact_phone: f.contact_phone, contact_time: f.contact_time,
        }});
        notice.value = '已创建团「' + d.group.name + '」，餐桌 #' + d.table.id;
        f.name = '';
        f.table_name = '';
        go('groups/' + d.group.id);
      } catch (e) { error.value = e.message; }
    }

    async function openTable() {
      if (!openForm.restaurant_id) { error.value = '请选择餐馆'; return; }
      error.value = '';
      notice.value = '';
      try {
        const d = await api('/api/tables', { method: 'POST', body: {
          chat_id: group.value.id, restaurant_id: openForm.restaurant_id,
          name: openForm.name, min_quantity: openForm.min_quantity || 1, deadline: openForm.deadline,
          serve_date: openForm.serve_date, meal_type: openForm.meal_type,
          delivery_address: openForm.delivery_address, delivery_time: openForm.delivery_time,
          contact_name: openForm.contact_name, contact_phone: openForm.contact_phone, contact_time: openForm.contact_time,
        }});
        openForm.name = '';
        if (d && d.table && d.table.id) {
          notice.value = '已开桌「' + d.table.name + '」餐桌 #' + d.table.id;
          go('tables/' + d.table.id);
        } else {
          await loadGroup(group.value.id);
        }
      } catch (e) { error.value = e.message; }
    }

    async function renameGroup() {
      const name = (renameName.value || '').trim();
      if (!name) { error.value = '请填写新团名'; return; }
      try {
        await api('/api/groups/' + group.value.id, { method: 'PATCH', body: { name } });
        renameName.value = '';
        notice.value = '已改名为「' + name + '」';
        await loadGroup(group.value.id);
      } catch (e) { error.value = e.message; }
    }

    async function deleteGroup() {
      if (!window.confirm('确认删除该团？已取消的餐桌会从列表移除。')) return;
      try {
        await api('/api/groups/' + group.value.id, { method: 'DELETE' });
        notice.value = '已删除该团';
        go('');
      } catch (e) { error.value = e.message; }
    }

    function initDailyOrder() {
      dailyOrder.qty = 1;
      dailyOrder.meat = [];
      dailyOrder.veg = [];
      const sets = dailySets.value;
      if (!sets.length) {
        dailyOrder.menu_item_id = 0;
      } else if (!sets.some((s) => s.id === dailyOrder.menu_item_id)) {
        dailyOrder.menu_item_id = sets[0].id;
      }
    }

    function resetDailySelection() {
      dailyOrder.qty = 1;
      dailyOrder.meat = [];
      dailyOrder.veg = [];
    }

    function toggleDaily(option, kind) {
      const arr = kind === 'meat' ? dailyOrder.meat : dailyOrder.veg;
      const idx = arr.indexOf(option.code);
      if (idx >= 0) {
        arr.splice(idx, 1);
        return;
      }
      const limit = kind === 'meat' ? dailyReq.value.meat : dailyReq.value.veg;
      if (arr.length >= limit) {
        showToast('最多选 ' + limit + ' 个' + (kind === 'meat' ? '荤菜' : '素菜'), true);
        return;
      }
      arr.push(option.code);
    }

    async function orderDaily() {
      if (!selectedDailySet.value) { error.value = '请选择套餐'; return; }
      if (!dailyReady.value) {
        error.value = '请按套餐要求选择荤菜和素菜';
        showToast('❌ 菜码数量不符合套餐', true);
        return;
      }
      const note = [...dailyOrder.meat, ...dailyOrder.veg].join(',');
      await order(selectedDailySet.value.id, selectedDailySet.value.name, note);
    }

    async function order(itemId, itemName, noteOverride) {
      if (submitting[itemId]) return; // 防抖：提交中再点无效，避免重复下单
      submitting[itemId] = true;
      try {
        const q = dailyOrder.menu_item_id === itemId && detail.value.daily_menu ? dailyOrder.qty : (qty[itemId] || 1);
        const note = noteOverride !== undefined
          ? String(noteOverride).trim()
          : (notes[itemId] || '').trim();
        if (detail.value.daily_menu && !note) {
          error.value = '请选择每日菜品菜码';
          showToast('❌ 请选择菜码', true);
          return;
        }
        const r = await api('/api/tables/' + detail.value.table.id + '/items', {
          method: 'POST', body: { menu_item_id: itemId, qty: q, note: note },
        });
        if (r.detail) detail.value = r.detail;
        const label = r.result.mode === 'supplement' ? '补餐已提交' : '已下单';
        notice.value = label;
        const name = itemName || (r.result && r.result.item) || '';
        showToast('✅ ' + label + '：' + name + ' ×' + q, false);
        if (detail.value.daily_menu) resetDailySelection();
      } catch (e) {
        error.value = e.message;
        showToast('❌ ' + e.message, true);
      } finally {
        submitting[itemId] = false;
      }
    }

    async function cancelItem(itemId) {
      try {
        const r = await api('/api/tables/' + detail.value.table.id + '/items/' + itemId, { method: 'DELETE' });
        if (r.detail) detail.value = r.detail;
      } catch (e) { error.value = e.message; }
    }

    async function doReorder() {
      if (!reorder.item_id) { error.value = '请选择菜品'; return; }
      try {
        const r = await api('/api/tables/' + detail.value.table.id + '/reorder', {
          method: 'POST', body: { menu_item_id: reorder.item_id, qty: reorder.qty || 1 },
        });
        if (r.detail) detail.value = r.detail;
        notice.value = '已换餐';
      } catch (e) { error.value = e.message; }
    }

    async function closeTable() {
      try {
        const r = await api('/api/tables/' + detail.value.table.id + '/close', { method: 'POST' });
        notice.value = r.dispatched ? '已截单，订单已进入发送队列' : '已截单，但订单未自动送达，请手动转发订单';
        await loadTable(detail.value.table.id);
      } catch (e) { error.value = e.message; }
    }

    async function cancelTable() {
      if (!window.confirm('确认取消该餐桌？已扣款将自动退回。')) return;
      try {
        await api('/api/tables/' + detail.value.table.id + '/cancel', { method: 'POST' });
        routeChanged();
      } catch (e) { error.value = e.message; }
    }

    async function boot() {
      loading.value = true;
      try {
        // data-auth-url 回退流程若失败会带回 ?login_error=
        const q = new URLSearchParams(window.location.search);
        if (q.get('login_error')) {
          error.value = q.get('login_error');
          history.replaceState(null, '', window.location.pathname + window.location.hash);
        }
        me.value = await fetchMe();
        if (me.value) { await routeChanged(); return; }
        const tg = window.Telegram && window.Telegram.WebApp;
        if (tg && tg.initData) {
          await api('/api/auth/webapp', { method: 'POST', body: { init_data: tg.initData } });
          me.value = await fetchMe();
          await routeChanged();
        } else {
          await loadMeta();
        }
      } catch (e) { error.value = e.message; }
      finally { loading.value = false; }
    }

    onMounted(async () => {
      const tg = window.Telegram && window.Telegram.WebApp;
      if (tg) { try { tg.ready(); tg.expand(); } catch (e) { /* ignore */ } }
      window.addEventListener('hashchange', () => { if (me.value) routeChanged(); });
      await boot();
      if (!me.value) renderWidget();
      else refreshNotifications();
    });

    return {
      loading, me, error, notice, toast, toastErr, submitting, meta, widgetEl, proofInput, route, groups, group, members, groupTables,
      restaurants, detail, newGroupForm, telegramGroups, renameName, openForm, qty, notes, reorder,
      dailyOrder, dailySets, selectedDailySet, dailyReq, dailyMeatOptions, dailyVegOptions, dailyReady,
      advance, advForm, advTotal, advInsufficient, advRestaurantName,
      wallets, bills, txs, topups, accounts, leaderOptions, topupForm, apiToken,
      isLeader, isOwner, reopenable, groupDeletable, canResend, overLimit,
      activeGroupTables, historyGroupTables, activeOwnerTables, historyOwnerTables, activeLeaderTables, historyLeaderTables,
      tableAction, deliveryForm, leader, acctForm,
      restaurants, restaurant, owner, ownerContact, ownerTable, newItem,
      unread, notif,
      go, fmtTime, devLogin, login, logout, createGroup, openTable, renameGroup, deleteGroup, order, cancelItem,
      switchAdvanceWeek, loadAdvanceRestaurant, saveAdvance, cancelAdvancePlan, retryAdvanceDay, revokeAdvanceAuth,
      advDayLocked,
      doReorder, closeTable, cancelTable, loadAccounts, submitTopup,
      toggleDaily, orderDaily, resetDailySelection,
      loadAccount, generateAPIToken, deleteAPIToken,
      extendTable, saveDelivery, resendOrder, reopenTable, settleTable, refundTable, confirmTopup, rejectTopup, sendRedPacket,
      saveAcct, deleteAcct, setAcctFile, refreshNotifications, markRead, markAllRead, openNotif,
      loadRestaurants, loadRestaurant, loadOwner, loadOwnerTable, saveOwnerContact, addItem, editItem, toggleItem,
      selectRestaurant, collapsed, toggle,
      joinTable, approveJoin, rejectJoin,
    };
  },
}).mount('#app');
