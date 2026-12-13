DELETE FROM tutorials WHERE title IN (
  'Instalando sua controladora',
  'Adicionando um sensor de solo',
  'Configurando a irrigação automática'
);

DELETE FROM faqs WHERE question IN (
  'Qual a diferença entre a controladora e o sensor?',
  'Por que meu sensor aparece offline?',
  'Como funciona a irrigação automática?',
  'O que significa a Saúde do Solo?',
  'Como coloco meus sensores no mapa?',
  'Como atualizo o firmware da controladora?',
  'Como removo uma controladora da minha conta?'
);
