import 'package:flutter/foundation.dart';

import 'mail_models.dart';

@immutable
class MailRuleCondition {
  const MailRuleCondition({
    required this.field,
    required this.operator,
    required this.value,
  });

  /// from | to | subject | body | has_attachment | folder_role
  final String field;

  /// contains | not_contains | equals | starts_with | ends_with | regex | is_true | is_false
  final String operator;
  final String value;

  factory MailRuleCondition.fromJson(Map<String, dynamic> json) =>
      MailRuleCondition(
        field: json['field'] as String? ?? 'from',
        operator: json['operator'] as String? ?? 'contains',
        value: json['value'] as String? ?? '',
      );

  Map<String, dynamic> toJson() => {
        'field': field,
        'operator': operator,
        'value': value,
      };

  MailRuleCondition copyWith({
    String? field,
    String? operator,
    String? value,
  }) =>
      MailRuleCondition(
        field: field ?? this.field,
        operator: operator ?? this.operator,
        value: value ?? this.value,
      );
}

@immutable
class MailRuleAction {
  const MailRuleAction({
    required this.type,
    this.value,
  });

  /// archive | mark_read | add_label | move_trash | skip_ai
  final String type;
  final String? value;

  factory MailRuleAction.fromJson(Map<String, dynamic> json) => MailRuleAction(
        type: json['type'] as String? ?? '',
        value: json['value'] as String?,
      );

  Map<String, dynamic> toJson() => {
        'type': type,
        if (value != null && value!.isNotEmpty) 'value': value,
      };

  MailRuleAction copyWith({String? type, String? value}) => MailRuleAction(
        type: type ?? this.type,
        value: value ?? this.value,
      );
}

@immutable
class MailRule {
  const MailRule({
    required this.id,
    this.userId = '',
    required this.name,
    this.priority = 0,
    this.enabled = true,
    this.matchMode = 'all',
    this.conditions = const [],
    this.actions = const [],
    this.createdAt = '',
    this.updatedAt = '',
  });

  final String id;
  final String userId;
  final String name;
  final int priority;
  final bool enabled;
  final String matchMode; // 'all' | 'any'
  final List<MailRuleCondition> conditions;
  final List<MailRuleAction> actions;
  final String createdAt;
  final String updatedAt;

  factory MailRule.fromJson(Map<String, dynamic> json) => MailRule(
        id: json['id'] as String? ?? '',
        userId: json['user_id'] as String? ?? '',
        name: json['name'] as String? ?? '',
        priority: (json['priority'] as num?)?.toInt() ?? 0,
        enabled: json['enabled'] as bool? ?? true,
        matchMode: json['match_mode'] as String? ?? 'all',
        conditions: (json['conditions'] as List<dynamic>?)
                ?.whereType<Map<String, dynamic>>()
                .map(MailRuleCondition.fromJson)
                .toList(growable: false) ??
            const [],
        actions: (json['actions'] as List<dynamic>?)
                ?.whereType<Map<String, dynamic>>()
                .map(MailRuleAction.fromJson)
                .toList(growable: false) ??
            const [],
        createdAt: json['created_at'] as String? ?? '',
        updatedAt: json['updated_at'] as String? ?? '',
      );

  Map<String, dynamic> toJson() => {
        'id': id,
        'user_id': userId,
        'name': name,
        'priority': priority,
        'enabled': enabled,
        'match_mode': matchMode,
        'conditions': conditions.map((e) => e.toJson()).toList(growable: false),
        'actions': actions.map((e) => e.toJson()).toList(growable: false),
        'created_at': createdAt,
        'updated_at': updatedAt,
      };

  MailRule copyWith({
    String? id,
    String? userId,
    String? name,
    int? priority,
    bool? enabled,
    String? matchMode,
    List<MailRuleCondition>? conditions,
    List<MailRuleAction>? actions,
    String? createdAt,
    String? updatedAt,
  }) =>
      MailRule(
        id: id ?? this.id,
        userId: userId ?? this.userId,
        name: name ?? this.name,
        priority: priority ?? this.priority,
        enabled: enabled ?? this.enabled,
        matchMode: matchMode ?? this.matchMode,
        conditions: conditions ?? this.conditions,
        actions: actions ?? this.actions,
        createdAt: createdAt ?? this.createdAt,
        updatedAt: updatedAt ?? this.updatedAt,
      );
}

@immutable
class MailRuleInput {
  const MailRuleInput({
    required this.name,
    this.priority,
    this.enabled,
    this.matchMode = 'all',
    this.conditions = const [],
    this.actions = const [],
  });

  final String name;
  final int? priority;
  final bool? enabled;
  final String matchMode;
  final List<MailRuleCondition> conditions;
  final List<MailRuleAction> actions;

  Map<String, dynamic> toJson() => {
        'name': name,
        if (priority != null) 'priority': priority,
        if (enabled != null) 'enabled': enabled,
        'match_mode': matchMode,
        'conditions': conditions.map((e) => e.toJson()).toList(growable: false),
        'actions': actions.map((e) => e.toJson()).toList(growable: false),
      };
}

@immutable
class TrustedSender {
  const TrustedSender({
    required this.id,
    required this.senderPattern,
    required this.createdAt,
  });

  final String id;
  final String senderPattern;
  final String createdAt;

  factory TrustedSender.fromJson(Map<String, dynamic> json) => TrustedSender(
        id: json['id'] as String? ?? '',
        senderPattern: json['sender_pattern'] as String? ?? '',
        createdAt: json['created_at'] as String? ?? '',
      );

  Map<String, dynamic> toJson() => {
        'id': id,
        'sender_pattern': senderPattern,
        'created_at': createdAt,
      };

  TrustedSender copyWith({
    String? id,
    String? senderPattern,
    String? createdAt,
  }) =>
      TrustedSender(
        id: id ?? this.id,
        senderPattern: senderPattern ?? this.senderPattern,
        createdAt: createdAt ?? this.createdAt,
      );
}

@immutable
class UnsubscribeResult {
  const UnsubscribeResult({
    required this.method,
    required this.executed,
    this.url,
    this.mailto,
    this.statusCode,
    required this.message,
  });

  final String method; // one_click_post | mailto | url
  final bool executed;
  final String? url;
  final String? mailto;
  final int? statusCode;
  final String message;

  factory UnsubscribeResult.fromJson(Map<String, dynamic> json) =>
      UnsubscribeResult(
        method: json['method'] as String? ?? '',
        executed: json['executed'] as bool? ?? false,
        url: json['url'] as String?,
        mailto: json['mailto'] as String?,
        statusCode: (json['status_code'] as num?)?.toInt(),
        message: json['message'] as String? ?? '',
      );

  Map<String, dynamic> toJson() => {
        'method': method,
        'executed': executed,
        if (url != null) 'url': url,
        if (mailto != null) 'mailto': mailto,
        if (statusCode != null) 'status_code': statusCode,
        'message': message,
      };

  UnsubscribeResult copyWith({
    String? method,
    bool? executed,
    String? url,
    String? mailto,
    int? statusCode,
    String? message,
  }) =>
      UnsubscribeResult(
        method: method ?? this.method,
        executed: executed ?? this.executed,
        url: url ?? this.url,
        mailto: mailto ?? this.mailto,
        statusCode: statusCode ?? this.statusCode,
        message: message ?? this.message,
      );
}

@immutable
class PrivacyAliasProviderView {
  const PrivacyAliasProviderView({
    required this.configured,
    this.provider,
    this.endpoint,
    required this.hasApiKey,
    this.updatedAt,
  });

  final bool configured;
  final String? provider;
  final String? endpoint;
  final bool hasApiKey;
  final String? updatedAt;

  factory PrivacyAliasProviderView.fromJson(Map<String, dynamic> json) =>
      PrivacyAliasProviderView(
        configured: json['configured'] as bool? ?? false,
        provider: json['provider'] as String?,
        endpoint: json['endpoint'] as String?,
        hasApiKey: json['has_api_key'] as bool? ?? false,
        updatedAt: json['updated_at'] as String?,
      );

  Map<String, dynamic> toJson() => {
        'configured': configured,
        if (provider != null) 'provider': provider,
        if (endpoint != null) 'endpoint': endpoint,
        'has_api_key': hasApiKey,
        if (updatedAt != null) 'updated_at': updatedAt,
      };

  PrivacyAliasProviderView copyWith({
    bool? configured,
    String? provider,
    String? endpoint,
    bool? hasApiKey,
    String? updatedAt,
  }) =>
      PrivacyAliasProviderView(
        configured: configured ?? this.configured,
        provider: provider ?? this.provider,
        endpoint: endpoint ?? this.endpoint,
        hasApiKey: hasApiKey ?? this.hasApiKey,
        updatedAt: updatedAt ?? this.updatedAt,
      );
}

@immutable
class PrivacyAlias {
  const PrivacyAlias({
    required this.id,
    required this.email,
    required this.enabled,
    required this.note,
    this.createdAt,
    required this.forwardCount,
    required this.blockCount,
  });

  final String id;
  final String email;
  final bool enabled;
  final String note;
  final String? createdAt;
  final int forwardCount;
  final int blockCount;

  factory PrivacyAlias.fromJson(Map<String, dynamic> json) => PrivacyAlias(
        id: json['id'] as String? ?? '',
        email: json['email'] as String? ?? '',
        enabled: json['enabled'] as bool? ?? true,
        note: json['note'] as String? ?? '',
        createdAt: json['created_at'] as String?,
        forwardCount: (json['forward_count'] as num?)?.toInt() ?? 0,
        blockCount: (json['block_count'] as num?)?.toInt() ?? 0,
      );

  Map<String, dynamic> toJson() => {
        'id': id,
        'email': email,
        'enabled': enabled,
        'note': note,
        if (createdAt != null) 'created_at': createdAt,
        'forward_count': forwardCount,
        'block_count': blockCount,
      };

  PrivacyAlias copyWith({
    String? id,
    String? email,
    bool? enabled,
    String? note,
    String? createdAt,
    int? forwardCount,
    int? blockCount,
  }) =>
      PrivacyAlias(
        id: id ?? this.id,
        email: email ?? this.email,
        enabled: enabled ?? this.enabled,
        note: note ?? this.note,
        createdAt: createdAt ?? this.createdAt,
        forwardCount: forwardCount ?? this.forwardCount,
        blockCount: blockCount ?? this.blockCount,
      );
}

@immutable
class PushPreferences {
  const PushPreferences({
    required this.enabled,
    required this.primaryOnly,
    required this.hidePreview,
    required this.quietHoursStart,
    required this.quietHoursEnd,
    this.timezone,
    this.locale,
    this.disabledAccountIds = const [],
    this.updatedAt,
  });

  final bool enabled;
  final bool primaryOnly;
  final bool hidePreview;
  final String quietHoursStart;
  final String quietHoursEnd;
  final String? timezone;
  final String? locale;
  final List<String> disabledAccountIds;
  final String? updatedAt;

  factory PushPreferences.fromJson(Map<String, dynamic> json) =>
      PushPreferences(
        enabled: json['enabled'] as bool? ?? false,
        primaryOnly: json['primary_only'] as bool? ?? false,
        hidePreview: json['hide_preview'] as bool? ?? false,
        quietHoursStart: json['quiet_hours_start'] as String? ?? '',
        quietHoursEnd: json['quiet_hours_end'] as String? ?? '',
        timezone: json['timezone'] as String?,
        locale: json['locale'] as String?,
        disabledAccountIds: (json['disabled_account_ids'] as List<dynamic>?)
                ?.map((e) => e.toString())
                .toList(growable: false) ??
            const [],
        updatedAt: json['updated_at'] as String?,
      );

  Map<String, dynamic> toJson() => {
        'enabled': enabled,
        'primary_only': primaryOnly,
        'hide_preview': hidePreview,
        'quiet_hours_start': quietHoursStart,
        'quiet_hours_end': quietHoursEnd,
        if (timezone != null) 'timezone': timezone,
        if (locale != null) 'locale': locale,
        'disabled_account_ids': disabledAccountIds,
        if (updatedAt != null) 'updated_at': updatedAt,
      };

  PushPreferences copyWith({
    bool? enabled,
    bool? primaryOnly,
    bool? hidePreview,
    String? quietHoursStart,
    String? quietHoursEnd,
    String? timezone,
    String? locale,
    List<String>? disabledAccountIds,
    String? updatedAt,
  }) =>
      PushPreferences(
        enabled: enabled ?? this.enabled,
        primaryOnly: primaryOnly ?? this.primaryOnly,
        hidePreview: hidePreview ?? this.hidePreview,
        quietHoursStart: quietHoursStart ?? this.quietHoursStart,
        quietHoursEnd: quietHoursEnd ?? this.quietHoursEnd,
        timezone: timezone ?? this.timezone,
        locale: locale ?? this.locale,
        disabledAccountIds: disabledAccountIds ?? this.disabledAccountIds,
        updatedAt: updatedAt ?? this.updatedAt,
      );
}

@immutable
class ScreenerSender {
  const ScreenerSender({
    required this.senderEmail,
    required this.senderName,
    required this.threadCount,
    required this.latestSubject,
    required this.latestSnippet,
    required this.latestAt,
    required this.latestThreadId,
  });

  final String senderEmail;
  final String senderName;
  final int threadCount;
  final String latestSubject;
  final String latestSnippet;
  final String latestAt;
  final String latestThreadId;

  factory ScreenerSender.fromJson(Map<String, dynamic> json) => ScreenerSender(
        senderEmail: json['sender_email'] as String? ?? '',
        senderName: json['sender_name'] as String? ?? '',
        threadCount: (json['thread_count'] as num?)?.toInt() ?? 0,
        latestSubject: json['latest_subject'] as String? ?? '',
        latestSnippet: json['latest_snippet'] as String? ?? '',
        latestAt: json['latest_at'] as String? ?? '',
        latestThreadId: json['latest_thread_id'] as String? ?? '',
      );

  Map<String, dynamic> toJson() => {
        'sender_email': senderEmail,
        'sender_name': senderName,
        'thread_count': threadCount,
        'latest_subject': latestSubject,
        'latest_snippet': latestSnippet,
        'latest_at': latestAt,
        'latest_thread_id': latestThreadId,
      };

  ScreenerSender copyWith({
    String? senderEmail,
    String? senderName,
    int? threadCount,
    String? latestSubject,
    String? latestSnippet,
    String? latestAt,
    String? latestThreadId,
  }) =>
      ScreenerSender(
        senderEmail: senderEmail ?? this.senderEmail,
        senderName: senderName ?? this.senderName,
        threadCount: threadCount ?? this.threadCount,
        latestSubject: latestSubject ?? this.latestSubject,
        latestSnippet: latestSnippet ?? this.latestSnippet,
        latestAt: latestAt ?? this.latestAt,
        latestThreadId: latestThreadId ?? this.latestThreadId,
      );
}

@immutable
class ScreenerRule {
  const ScreenerRule({
    required this.id,
    required this.senderMatch,
    required this.decision,
    required this.displayName,
    required this.sampleSubj,
    required this.updatedAt,
  });

  final String id;
  final String senderMatch;
  final String decision; // 'allow' | 'block'
  final String displayName;
  final String sampleSubj;
  final String updatedAt;

  factory ScreenerRule.fromJson(Map<String, dynamic> json) => ScreenerRule(
        id: json['id'] as String? ?? '',
        senderMatch: json['sender_match'] as String? ?? '',
        decision: json['decision'] as String? ?? 'allow',
        displayName: json['display_name'] as String? ?? '',
        sampleSubj: json['sample_subj'] as String? ?? '',
        updatedAt: json['updated_at'] as String? ?? '',
      );

  Map<String, dynamic> toJson() => {
        'id': id,
        'sender_match': senderMatch,
        'decision': decision,
        'display_name': displayName,
        'sample_subj': sampleSubj,
        'updated_at': updatedAt,
      };

  ScreenerRule copyWith({
    String? id,
    String? senderMatch,
    String? decision,
    String? displayName,
    String? sampleSubj,
    String? updatedAt,
  }) =>
      ScreenerRule(
        id: id ?? this.id,
        senderMatch: senderMatch ?? this.senderMatch,
        decision: decision ?? this.decision,
        displayName: displayName ?? this.displayName,
        sampleSubj: sampleSubj ?? this.sampleSubj,
        updatedAt: updatedAt ?? this.updatedAt,
      );
}

@immutable
class ScreenerSummary {
  const ScreenerSummary({
    required this.enabled,
    this.pending = const [],
    this.rules = const [],
  });

  final bool enabled;
  final List<ScreenerSender> pending;
  final List<ScreenerRule> rules;

  factory ScreenerSummary.fromJson(Map<String, dynamic> json) =>
      ScreenerSummary(
        enabled: json['enabled'] as bool? ?? false,
        pending: (json['pending'] as List<dynamic>?)
                ?.whereType<Map<String, dynamic>>()
                .map(ScreenerSender.fromJson)
                .toList(growable: false) ??
            const [],
        rules: (json['rules'] as List<dynamic>?)
                ?.whereType<Map<String, dynamic>>()
                .map(ScreenerRule.fromJson)
                .toList(growable: false) ??
            const [],
      );

  Map<String, dynamic> toJson() => {
        'enabled': enabled,
        'pending': pending.map((e) => e.toJson()).toList(growable: false),
        'rules': rules.map((e) => e.toJson()).toList(growable: false),
      };

  ScreenerSummary copyWith({
    bool? enabled,
    List<ScreenerSender>? pending,
    List<ScreenerRule>? rules,
  }) =>
      ScreenerSummary(
        enabled: enabled ?? this.enabled,
        pending: pending ?? this.pending,
        rules: rules ?? this.rules,
      );
}

@immutable
class SubscriptionSender {
  const SubscriptionSender({
    required this.senderEmail,
    required this.senderName,
    required this.totalMessages,
    required this.unreadMessages,
    required this.readRatePct,
    required this.latestSentAt,
    required this.latestThreadId,
    required this.supportsOneClick,
    required this.unsubscribeUrl,
    required this.alreadyUnsubscribed,
  });

  final String senderEmail;
  final String senderName;
  final int totalMessages;
  final int unreadMessages;
  final num readRatePct;
  final String latestSentAt;
  final String latestThreadId;
  final bool supportsOneClick;
  final String unsubscribeUrl;
  final bool alreadyUnsubscribed;

  factory SubscriptionSender.fromJson(Map<String, dynamic> json) =>
      SubscriptionSender(
        senderEmail: json['sender_email'] as String? ?? '',
        senderName: json['sender_name'] as String? ?? '',
        totalMessages: (json['total_messages'] as num?)?.toInt() ?? 0,
        unreadMessages: (json['unread_messages'] as num?)?.toInt() ?? 0,
        readRatePct: json['read_rate_pct'] as num? ?? 0,
        latestSentAt: json['latest_sent_at'] as String? ?? '',
        latestThreadId: json['latest_thread_id'] as String? ?? '',
        supportsOneClick: json['supports_one_click'] as bool? ?? false,
        unsubscribeUrl: json['unsubscribe_url'] as String? ?? '',
        alreadyUnsubscribed: json['already_unsubscribed'] as bool? ?? false,
      );

  Map<String, dynamic> toJson() => {
        'sender_email': senderEmail,
        'sender_name': senderName,
        'total_messages': totalMessages,
        'unread_messages': unreadMessages,
        'read_rate_pct': readRatePct,
        'latest_sent_at': latestSentAt,
        'latest_thread_id': latestThreadId,
        'supports_one_click': supportsOneClick,
        'unsubscribe_url': unsubscribeUrl,
        'already_unsubscribed': alreadyUnsubscribed,
      };

  SubscriptionSender copyWith({
    String? senderEmail,
    String? senderName,
    int? totalMessages,
    int? unreadMessages,
    num? readRatePct,
    String? latestSentAt,
    String? latestThreadId,
    bool? supportsOneClick,
    String? unsubscribeUrl,
    bool? alreadyUnsubscribed,
  }) =>
      SubscriptionSender(
        senderEmail: senderEmail ?? this.senderEmail,
        senderName: senderName ?? this.senderName,
        totalMessages: totalMessages ?? this.totalMessages,
        unreadMessages: unreadMessages ?? this.unreadMessages,
        readRatePct: readRatePct ?? this.readRatePct,
        latestSentAt: latestSentAt ?? this.latestSentAt,
        latestThreadId: latestThreadId ?? this.latestThreadId,
        supportsOneClick: supportsOneClick ?? this.supportsOneClick,
        unsubscribeUrl: unsubscribeUrl ?? this.unsubscribeUrl,
        alreadyUnsubscribed: alreadyUnsubscribed ?? this.alreadyUnsubscribed,
      );
}

@immutable
class BulkUnsubscribeFailure {
  const BulkUnsubscribeFailure({
    required this.senderEmail,
    required this.error,
  });

  final String senderEmail;
  final String error;

  factory BulkUnsubscribeFailure.fromJson(Map<String, dynamic> json) =>
      BulkUnsubscribeFailure(
        senderEmail: json['sender_email'] as String? ?? '',
        error: json['error'] as String? ?? '',
      );

  Map<String, dynamic> toJson() => {
        'sender_email': senderEmail,
        'error': error,
      };
}

@immutable
class BulkUnsubscribeManualItem {
  const BulkUnsubscribeManualItem({
    required this.senderEmail,
    required this.method,
    required this.target,
  });

  final String senderEmail;
  final String method; // 'mailto' | 'url'
  final String target;

  factory BulkUnsubscribeManualItem.fromJson(Map<String, dynamic> json) =>
      BulkUnsubscribeManualItem(
        senderEmail: json['sender_email'] as String? ?? '',
        method: json['method'] as String? ?? 'url',
        target: json['target'] as String? ?? '',
      );

  Map<String, dynamic> toJson() => {
        'sender_email': senderEmail,
        'method': method,
        'target': target,
      };
}

@immutable
class BulkUnsubscribeResult {
  const BulkUnsubscribeResult({
    required this.unsubscribedCount,
    required this.archivedThreads,
    this.failed = const [],
    this.manualRequired = const [],
  });

  final int unsubscribedCount;
  final int archivedThreads;
  final List<BulkUnsubscribeFailure> failed;
  final List<BulkUnsubscribeManualItem> manualRequired;

  factory BulkUnsubscribeResult.fromJson(Map<String, dynamic> json) =>
      BulkUnsubscribeResult(
        unsubscribedCount: (json['unsubscribed_count'] as num?)?.toInt() ?? 0,
        archivedThreads: (json['archived_threads'] as num?)?.toInt() ?? 0,
        failed: (json['failed'] as List<dynamic>?)
                ?.whereType<Map<String, dynamic>>()
                .map(BulkUnsubscribeFailure.fromJson)
                .toList(growable: false) ??
            const [],
        manualRequired: (json['manual_required'] as List<dynamic>?)
                ?.whereType<Map<String, dynamic>>()
                .map(BulkUnsubscribeManualItem.fromJson)
                .toList(growable: false) ??
            const [],
      );

  Map<String, dynamic> toJson() => {
        'unsubscribed_count': unsubscribedCount,
        'archived_threads': archivedThreads,
        'failed': failed.map((e) => e.toJson()).toList(growable: false),
        'manual_required':
            manualRequired.map((e) => e.toJson()).toList(growable: false),
      };
}

@immutable
class FeedItem {
  const FeedItem({
    required this.threadId,
    required this.messageId,
    required this.accountId,
    required this.accountEmail,
    required this.accountName,
    required this.accountColor,
    required this.subject,
    required this.fromName,
    required this.fromEmail,
    required this.sentAt,
    required this.isRead,
    required this.isStarred,
    required this.snippet,
    required this.bodyHtml,
    required this.bodyText,
    required this.listUnsubscribeUrl,
    required this.listUnsubscribePost,
    this.attachments = const [],
  });

  final String threadId;
  final String messageId;
  final String accountId;
  final String accountEmail;
  final String accountName;
  final String accountColor;
  final String subject;
  final String fromName;
  final String fromEmail;
  final String sentAt;
  final bool isRead;
  final bool isStarred;
  final String snippet;
  final String bodyHtml;
  final String bodyText;
  final String listUnsubscribeUrl;
  final bool listUnsubscribePost;
  final List<AttachmentMeta> attachments;

  factory FeedItem.fromJson(Map<String, dynamic> json) => FeedItem(
        threadId: json['thread_id'] as String? ?? '',
        messageId: json['message_id'] as String? ?? '',
        accountId: json['account_id'] as String? ?? '',
        accountEmail: json['account_email'] as String? ?? '',
        accountName: json['account_name'] as String? ?? '',
        accountColor: json['account_color'] as String? ?? '#3b82f6',
        subject: json['subject'] as String? ?? '',
        fromName: json['from_name'] as String? ?? '',
        fromEmail: json['from_email'] as String? ?? '',
        sentAt: json['sent_at'] as String? ?? '',
        isRead: json['is_read'] as bool? ?? false,
        isStarred: json['is_starred'] as bool? ?? false,
        snippet: json['snippet'] as String? ?? '',
        bodyHtml: json['body_html'] as String? ?? '',
        bodyText: json['body_text'] as String? ?? '',
        listUnsubscribeUrl: json['list_unsubscribe_url'] as String? ?? '',
        listUnsubscribePost: json['list_unsubscribe_post'] as bool? ?? false,
        attachments: (json['attachments'] as List<dynamic>?)
                ?.whereType<Map<String, dynamic>>()
                .map(AttachmentMeta.fromJson)
                .toList(growable: false) ??
            const [],
      );

  Map<String, dynamic> toJson() => {
        'thread_id': threadId,
        'message_id': messageId,
        'account_id': accountId,
        'account_email': accountEmail,
        'account_name': accountName,
        'account_color': accountColor,
        'subject': subject,
        'from_name': fromName,
        'from_email': fromEmail,
        'sent_at': sentAt,
        'is_read': isRead,
        'is_starred': isStarred,
        'snippet': snippet,
        'body_html': bodyHtml,
        'body_text': bodyText,
        'list_unsubscribe_url': listUnsubscribeUrl,
        'list_unsubscribe_post': listUnsubscribePost,
        'attachments':
            attachments.map((e) => e.toJson()).toList(growable: false),
      };

  FeedItem copyWith({
    String? threadId,
    String? messageId,
    String? accountId,
    String? accountEmail,
    String? accountName,
    String? accountColor,
    String? subject,
    String? fromName,
    String? fromEmail,
    String? sentAt,
    bool? isRead,
    bool? isStarred,
    String? snippet,
    String? bodyHtml,
    String? bodyText,
    String? listUnsubscribeUrl,
    bool? listUnsubscribePost,
    List<AttachmentMeta>? attachments,
  }) =>
      FeedItem(
        threadId: threadId ?? this.threadId,
        messageId: messageId ?? this.messageId,
        accountId: accountId ?? this.accountId,
        accountEmail: accountEmail ?? this.accountEmail,
        accountName: accountName ?? this.accountName,
        accountColor: accountColor ?? this.accountColor,
        subject: subject ?? this.subject,
        fromName: fromName ?? this.fromName,
        fromEmail: fromEmail ?? this.fromEmail,
        sentAt: sentAt ?? this.sentAt,
        isRead: isRead ?? this.isRead,
        isStarred: isStarred ?? this.isStarred,
        snippet: snippet ?? this.snippet,
        bodyHtml: bodyHtml ?? this.bodyHtml,
        bodyText: bodyText ?? this.bodyText,
        listUnsubscribeUrl: listUnsubscribeUrl ?? this.listUnsubscribeUrl,
        listUnsubscribePost: listUnsubscribePost ?? this.listUnsubscribePost,
        attachments: attachments ?? this.attachments,
      );
}

@immutable
class FeedPage {
  const FeedPage({
    this.items = const [],
    this.offset = 0,
    this.limit = 30,
    this.hasMore = false,
  });

  final List<FeedItem> items;
  final int offset;
  final int limit;
  final bool hasMore;

  factory FeedPage.fromJson(
    Map<String, dynamic> json, {
    int offset = 0,
    int limit = 30,
  }) {
    final items = (json['items'] as List<dynamic>?)
            ?.whereType<Map<String, dynamic>>()
            .map(FeedItem.fromJson)
            .toList(growable: false) ??
        const [];
    return FeedPage(
      items: items,
      offset: (json['offset'] as num?)?.toInt() ?? offset,
      limit: (json['limit'] as num?)?.toInt() ?? limit,
      hasMore: json['has_more'] as bool? ?? items.length >= limit,
    );
  }

  Map<String, dynamic> toJson() => {
        'items': items.map((e) => e.toJson()).toList(growable: false),
        'offset': offset,
        'limit': limit,
        'has_more': hasMore,
      };

  FeedPage copyWith({
    List<FeedItem>? items,
    int? offset,
    int? limit,
    bool? hasMore,
  }) =>
      FeedPage(
        items: items ?? this.items,
        offset: offset ?? this.offset,
        limit: limit ?? this.limit,
        hasMore: hasMore ?? this.hasMore,
      );
}

enum MigrationExportScope {
  configOnly('config_only'),
  full('full');

  const MigrationExportScope(this.wireValue);
  final String wireValue;

  static MigrationExportScope fromWire(String? raw) {
    if (raw == 'config_only') return MigrationExportScope.configOnly;
    return MigrationExportScope.full;
  }
}

@immutable
class MigrationRestoreSummary {
  const MigrationRestoreSummary({
    required this.scope,
    required this.accountsCreated,
    required this.accountsUpdated,
    required this.accountsCredentialsRestored,
    this.authRequiredAccounts = const [],
    required this.labelsRestored,
    required this.rulesRestored,
    required this.templatesRestored,
    required this.contactsRestored,
    required this.trustedSendersRestored,
    required this.screenerSendersRestored,
    required this.unsubscribedRestored,
    required this.notesRestored,
    required this.privacyRestored,
    required this.aiConfigRestored,
    required this.aiKeyRestored,
    required this.aliasKeyRestored,
    required this.hasCredentialsVault,
    required this.credentialsUnlocked,
    required this.messagesImported,
    required this.messagesSkipped,
    required this.messagesFailed,
  });

  final String scope;
  final int accountsCreated;
  final int accountsUpdated;
  final int accountsCredentialsRestored;
  final List<String> authRequiredAccounts;
  final int labelsRestored;
  final int rulesRestored;
  final int templatesRestored;
  final int contactsRestored;
  final int trustedSendersRestored;
  final int screenerSendersRestored;
  final int unsubscribedRestored;
  final int notesRestored;
  final bool privacyRestored;
  final bool aiConfigRestored;
  final bool aiKeyRestored;
  final bool aliasKeyRestored;
  final bool hasCredentialsVault;
  final bool credentialsUnlocked;
  final int messagesImported;
  final int messagesSkipped;
  final int messagesFailed;

  factory MigrationRestoreSummary.fromJson(Map<String, dynamic> json) =>
      MigrationRestoreSummary(
        scope: json['scope'] as String? ?? 'full',
        accountsCreated: (json['accounts_created'] as num?)?.toInt() ?? 0,
        accountsUpdated: (json['accounts_updated'] as num?)?.toInt() ?? 0,
        accountsCredentialsRestored:
            (json['accounts_credentials_restored'] as num?)?.toInt() ?? 0,
        authRequiredAccounts: (json['auth_required_accounts'] as List<dynamic>?)
                ?.map((e) => e.toString())
                .toList(growable: false) ??
            const [],
        labelsRestored: (json['labels_restored'] as num?)?.toInt() ?? 0,
        rulesRestored: (json['rules_restored'] as num?)?.toInt() ?? 0,
        templatesRestored: (json['templates_restored'] as num?)?.toInt() ?? 0,
        contactsRestored: (json['contacts_restored'] as num?)?.toInt() ?? 0,
        trustedSendersRestored:
            (json['trusted_senders_restored'] as num?)?.toInt() ?? 0,
        screenerSendersRestored:
            (json['screener_senders_restored'] as num?)?.toInt() ?? 0,
        unsubscribedRestored:
            (json['unsubscribed_restored'] as num?)?.toInt() ?? 0,
        notesRestored: (json['notes_restored'] as num?)?.toInt() ?? 0,
        privacyRestored: json['privacy_restored'] as bool? ?? false,
        aiConfigRestored: json['ai_config_restored'] as bool? ?? false,
        aiKeyRestored: json['ai_key_restored'] as bool? ?? false,
        aliasKeyRestored: json['alias_key_restored'] as bool? ?? false,
        hasCredentialsVault: json['has_credentials_vault'] as bool? ?? false,
        credentialsUnlocked: json['credentials_unlocked'] as bool? ?? false,
        messagesImported: (json['messages_imported'] as num?)?.toInt() ?? 0,
        messagesSkipped: (json['messages_skipped'] as num?)?.toInt() ?? 0,
        messagesFailed: (json['messages_failed'] as num?)?.toInt() ?? 0,
      );

  Map<String, dynamic> toJson() => {
        'scope': scope,
        'accounts_created': accountsCreated,
        'accounts_updated': accountsUpdated,
        'accounts_credentials_restored': accountsCredentialsRestored,
        'auth_required_accounts': authRequiredAccounts,
        'labels_restored': labelsRestored,
        'rules_restored': rulesRestored,
        'templates_restored': templatesRestored,
        'contacts_restored': contactsRestored,
        'trusted_senders_restored': trustedSendersRestored,
        'screener_senders_restored': screenerSendersRestored,
        'unsubscribed_restored': unsubscribedRestored,
        'notes_restored': notesRestored,
        'privacy_restored': privacyRestored,
        'ai_config_restored': aiConfigRestored,
        'ai_key_restored': aiKeyRestored,
        'alias_key_restored': aliasKeyRestored,
        'has_credentials_vault': hasCredentialsVault,
        'credentials_unlocked': credentialsUnlocked,
        'messages_imported': messagesImported,
        'messages_skipped': messagesSkipped,
        'messages_failed': messagesFailed,
      };
}

@immutable
class AccountImportResult {
  const AccountImportResult({
    required this.imported,
    required this.skipped,
    required this.failed,
  });

  final int imported;
  final int skipped;
  final int failed;

  factory AccountImportResult.fromJson(Map<String, dynamic> json) =>
      AccountImportResult(
        imported: (json['imported'] as num?)?.toInt() ?? 0,
        skipped: (json['skipped'] as num?)?.toInt() ?? 0,
        failed: (json['failed'] as num?)?.toInt() ?? 0,
      );

  Map<String, dynamic> toJson() => {
        'imported': imported,
        'skipped': skipped,
        'failed': failed,
      };

  AccountImportResult copyWith({int? imported, int? skipped, int? failed}) =>
      AccountImportResult(
        imported: imported ?? this.imported,
        skipped: skipped ?? this.skipped,
        failed: failed ?? this.failed,
      );
}

@immutable
class PrivacyHit {
  const PrivacyHit({
    required this.kind,
    required this.ruleId,
    required this.ruleName,
    required this.start,
    required this.end,
    required this.original,
    required this.surrogate,
    required this.highRisk,
  });

  final String kind;
  final String ruleId;
  final String ruleName;
  final int start;
  final int end;
  final String original;
  final String surrogate;
  final bool highRisk;

  factory PrivacyHit.fromJson(Map<String, dynamic> json) => PrivacyHit(
        kind: json['kind'] as String? ?? '',
        ruleId: json['rule_id'] as String? ?? '',
        ruleName: json['rule_name'] as String? ?? '',
        start: (json['start'] as num?)?.toInt() ?? 0,
        end: (json['end'] as num?)?.toInt() ?? 0,
        original: json['original'] as String? ?? '',
        surrogate: json['surrogate'] as String? ?? '',
        highRisk: json['high_risk'] as bool? ?? false,
      );

  Map<String, dynamic> toJson() => {
        'kind': kind,
        'rule_id': ruleId,
        'rule_name': ruleName,
        'start': start,
        'end': end,
        'original': original,
        'surrogate': surrogate,
        'high_risk': highRisk,
      };

  PrivacyHit copyWith({
    String? kind,
    String? ruleId,
    String? ruleName,
    int? start,
    int? end,
    String? original,
    String? surrogate,
    bool? highRisk,
  }) =>
      PrivacyHit(
        kind: kind ?? this.kind,
        ruleId: ruleId ?? this.ruleId,
        ruleName: ruleName ?? this.ruleName,
        start: start ?? this.start,
        end: end ?? this.end,
        original: original ?? this.original,
        surrogate: surrogate ?? this.surrogate,
        highRisk: highRisk ?? this.highRisk,
      );
}

@immutable
class PrivacyTryItResult {
  const PrivacyTryItResult({
    this.hits = const [],
    required this.maskedText,
    required this.restoredText,
    this.summaryByKind = const {},
  });

  final List<PrivacyHit> hits;
  final String maskedText;
  final String restoredText;
  final Map<String, int> summaryByKind;

  factory PrivacyTryItResult.fromJson(Map<String, dynamic> json) {
    final summaryRaw = json['summary_by_kind'];
    final summary = summaryRaw is Map
        ? summaryRaw.map(
            (k, v) => MapEntry(k.toString(), (v as num?)?.toInt() ?? 0),
          )
        : const <String, int>{};
    return PrivacyTryItResult(
      hits: (json['hits'] as List<dynamic>?)
              ?.whereType<Map<String, dynamic>>()
              .map(PrivacyHit.fromJson)
              .toList(growable: false) ??
          const [],
      maskedText: json['masked_text'] as String? ?? '',
      restoredText: json['restored_text'] as String? ?? '',
      summaryByKind: summary,
    );
  }

  Map<String, dynamic> toJson() => {
        'hits': hits.map((e) => e.toJson()).toList(growable: false),
        'masked_text': maskedText,
        'restored_text': restoredText,
        'summary_by_kind': summaryByKind,
      };
}

@immutable
class PrivacyRule {
  const PrivacyRule({
    required this.id,
    required this.name,
    required this.kind,
    required this.pattern,
    this.builtin = false,
    this.enabled = true,
    this.highRisk = false,
  });

  final String id;
  final String name;
  final String kind;
  final String pattern;
  final bool builtin;
  final bool enabled;
  final bool highRisk;

  factory PrivacyRule.fromJson(Map<String, dynamic> json) => PrivacyRule(
        id: json['id'] as String? ?? '',
        name: json['name'] as String? ?? '',
        kind: json['kind'] as String? ?? 'CUSTOM',
        pattern: json['pattern'] as String? ?? '',
        builtin: json['builtin'] as bool? ?? false,
        enabled: json['enabled'] as bool? ?? true,
        highRisk: json['high_risk'] as bool? ?? false,
      );

  Map<String, dynamic> toJson() => {
        'id': id,
        'name': name,
        'kind': kind,
        'pattern': pattern,
        'builtin': builtin,
        'enabled': enabled,
        'high_risk': highRisk,
      };

  PrivacyRule copyWith({
    String? id,
    String? name,
    String? kind,
    String? pattern,
    bool? builtin,
    bool? enabled,
    bool? highRisk,
  }) =>
      PrivacyRule(
        id: id ?? this.id,
        name: name ?? this.name,
        kind: kind ?? this.kind,
        pattern: pattern ?? this.pattern,
        builtin: builtin ?? this.builtin,
        enabled: enabled ?? this.enabled,
        highRisk: highRisk ?? this.highRisk,
      );
}

@immutable
class UserPrivacyOverlay {
  const UserPrivacyOverlay({
    this.enabled = true,
    this.mode = '',
    this.allowlist = const [],
    this.customRules = const [],
  });

  final bool enabled;

  /// '' (inherit) | 'obfuscate' | 'placeholder'
  final String mode;
  final List<String> allowlist;
  final List<PrivacyRule> customRules;

  factory UserPrivacyOverlay.fromJson(Map<String, dynamic> json) =>
      UserPrivacyOverlay(
        enabled: json['enabled'] as bool? ?? true,
        mode: json['mode'] as String? ?? '',
        allowlist: (json['allowlist'] as List<dynamic>?)
                ?.map((e) => e.toString())
                .toList(growable: false) ??
            const [],
        customRules: (json['custom_rules'] as List<dynamic>?)
                ?.whereType<Map<String, dynamic>>()
                .map(PrivacyRule.fromJson)
                .toList(growable: false) ??
            const [],
      );

  Map<String, dynamic> toJson() => {
        'enabled': enabled,
        'mode': mode,
        'allowlist': allowlist,
        'custom_rules':
            customRules.map((e) => e.toJson()).toList(growable: false),
      };

  UserPrivacyOverlay copyWith({
    bool? enabled,
    String? mode,
    List<String>? allowlist,
    List<PrivacyRule>? customRules,
  }) =>
      UserPrivacyOverlay(
        enabled: enabled ?? this.enabled,
        mode: mode ?? this.mode,
        allowlist: allowlist ?? this.allowlist,
        customRules: customRules ?? this.customRules,
      );
}
